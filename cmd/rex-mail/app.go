package main

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"rex-mail/internal/remote"
	"rex-mail/internal/rexplugin"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// backend carries out the UI's mail commands. run is called off the app's
// goroutine, one command at a time and in the order that the UI gave them, and
// may block.
// It reports a failure as ui.Failed.
type backend interface {
	// message is the one that the block was created to show, if any.
	message() (ui.Place, bool)
	run(ui.Cmd) ui.Msg
	// known is what can be answered to a command before it is run, or nil. It
	// is called as run is, but does not block.
	known(ui.Cmd) ui.Msg
	// recount is called after run has listed folders without counting them. What
	// it returns gives the answer with counts, beside later runs, and whether
	// the block is still on that account.
	recount(ui.FoldersLoaded) func() (answer ui.Msg, current func() bool)
	// markRead is run for commands that each mark a message of one folder
	// read.
	markRead([]ui.SetFlag) []ui.Msg
	// watcher is called between runs, and what it returns runs beside them
	// until ctx ends, telling send what happens to the folder.
	watcher(ui.FolderID) func(ctx context.Context, send func(ui.Msg))
	// join makes the block one of those that are told of every account's inbox
	// and of the drafts, until leave.
	join(stateDir string, block *member) (leave func())
	// pause holds back the new-mail mark of every block until a time, or lets it
	// through when the time is zero.
	pause(until time.Time)
	// draft does something with a draft for a block, at once and not in turn
	// with run. It may block.
	draft(block string, cmd ui.DraftDo) error
}

// titleWidth is the most cells of a subject that name a block.
const titleWidth = 60

// app is one inbox block: the UI between the terminal and the mail.
type app struct {
	post func(func())
	mail backend
	log  *log.Logger

	model    ui.Model
	size     term.Size
	renderer term.Renderer

	// What is done for the open message stops when the user leaves it.
	reading    message
	ctx        context.Context
	leave      context.CancelFunc
	stopRaster context.CancelFunc // of the raster in progress, once there was one
	stopLayout context.CancelFunc // of the layout in progress, once there was one
	running    sync.WaitGroup     // what runs for a message, and the watch
	stopWatch  context.CancelFunc // of the folder watched, once there was one
	leaveInbox func()             // stops being told of the inboxes
	loader     remote.Loader      // of what a message refers to on the web

	// after runs f once the delay that the UI asked for is over. Tests
	// shorten it.
	after func(delay time.Duration, f func())

	block     string    // the ID of the block
	saved     placeFile // where the block's place is kept
	kept      ui.Place  // the latest place saved
	scratch   string    // where files for other programs go, or ""
	clipboard []byte    // waiting to be written to the terminal
	titled    string    // the title that the terminal has, or ""

	answered chan struct{} // closed once the latest command has its answer
	listing  atomic.Int64  // the Gen of the latest ui.LoadFolder
	opening  atomic.Int64  // counts the ui.OpenMessage commands
	counting atomic.Int64  // counts the ui.LoadFolders commands

	mu   sync.Mutex
	tail *readMarks // at the end of the queue, while it can take more
}

// readMarks is the read marks that one request to the server makes. Holding j
// marks each message passed, and a request for each would pile up ahead of the
// next thing asked for.
type readMarks struct{ cmds []ui.SetFlag }

type message struct {
	folder ui.FolderID
	id     ui.MessageID
}

func newApp(info rexplugin.BlockInfo, mail backend, log *log.Logger) *app {
	model, cmds := ui.New()
	a := &app{block: info.ID, post: info.Post, mail: mail, log: log, model: model, stopRaster: func() {}, stopLayout: func() {}, stopWatch: func() {},
		after: func(d time.Duration, f func()) { time.AfterFunc(d, f) }, saved: placeFileOf(info.StateDir, info.ID), scratch: info.ScratchDir}
	a.ctx, a.leave = context.WithCancel(context.Background())
	place, ok := a.saved.load()
	ok = ok && info.Restored
	if ok {
		a.kept = place
	} else {
		place, ok = mail.message()
	}
	a.leaveInbox = mail.join(info.StateDir, &member{session: info.SessionID, block: info.ID, alone: ok && place.Only, tell: a.answer})
	if ok {
		// The command of ui.New is for a place that this replaces. A block that
		// is new was asked for by the user, message and all.
		a.update(ui.Go{Place: place, Chosen: !info.Restored})
	} else {
		a.run(cmds)
	}
	return a
}

// Discard forgets the block's place, since the block will not come back.
func (a *app) Discard() {
	if err := a.saved.remove(); err != nil {
		a.log.Printf("block %s: %v", a.block, err)
	}
}

func (a *app) Resize(size rexplugin.Size) {
	a.size = term.Size{Columns: size.Columns, Rows: size.Rows}
	a.renderer.Reset()
	a.titled = ""
	a.update(ui.Resized{Size: a.size, Cell: term.CellSize{Width: size.CellWidth, Height: size.CellHeight}})
}

func (a *app) Input(ev tea.Msg) {
	if reply, ok := ev.(uv.KittyGraphicsEvent); ok {
		a.log.Printf("graphics reply: image %d, %q", reply.Options.ID, reply.Payload)
	}
	a.update(ui.Input{Event: ev})
}

func (a *app) Render() []byte {
	out := append(a.renderer.Render(ui.View(a.model, a.size)), a.clipboard...)
	a.clipboard = nil
	if title, ok := a.title(); ok && title != a.titled {
		a.titled = title
		out = fmt.Appendf(out, "\x1b]2;%s\x07", title)
	}
	return out
}

func (a *app) Shown() { a.model = a.model.Shown() }

// blockTitle names the block. Rex has no icon for the block of a plugin.
const blockTitle = "📬 Mail"

// title is what the terminal's title, which names the block's tab, is to be: the
// subject of the one message, or else the unread count. A count that no longer
// holds, of an account that was left, is taken off.
func (a *app) title() (string, bool) {
	if subject, alone := a.model.Alone(); alone {
		subject = strings.TrimSpace(term.Clean(subject, ' '))
		return cmp.Or(term.Truncate(subject, titleWidth), "Message"), true
	}
	unread, ok := a.model.Unread()
	if unread > 0 {
		return fmt.Sprintf("%s (%d)", blockTitle, unread), true
	}
	return blockTitle, ok || a.titled != ""
}

// Close stops the watch and what is done for the open message, the browser with
// it, and waits for them to be over.
func (a *app) Close() {
	a.leaveInbox()
	a.stopWatch()
	a.leave()
	a.running.Wait()
}

func (a *app) update(msg ui.Msg) {
	model, cmds := ui.Update(a.model, msg)
	a.model = model
	if folder, id := model.Reading(); (message{folder, id}) != a.reading {
		a.leave()
		a.reading = message{folder, id}
		a.ctx, a.leave = context.WithCancel(context.Background())
	}
	a.save()
	a.run(cmds)
}

// save keeps the block's place when it has changed, for a restart to return to.
func (a *app) save() {
	place, ok := a.model.Place()
	if !ok || place == a.kept {
		return
	}
	a.kept = place
	if err := a.saved.save(place); err != nil {
		a.log.Printf("block %s: cannot save its place: %v", a.block, err)
	}
}

// run starts cmds. Those that render do not wait for the mail server.
func (a *app) run(cmds []ui.Cmd) {
	for _, cmd := range cmds {
		switch cmd := cmd.(type) {
		case ui.LayOut:
			// Each replaces the last, whose answer would be out of date.
			a.stopLayout()
			ctx, stop := context.WithCancel(a.ctx)
			a.stopLayout = stop
			a.forMessage(ctx, func() ui.Msg { return layOut(ctx, cmd) })
		case ui.Rasterize:
			a.stopRaster()
			ctx, stop := context.WithCancel(a.ctx)
			a.stopRaster = stop
			a.forMessage(ctx, func() ui.Msg { return rasterize(ctx, a.loader, cmd) })
		case ui.FetchImages:
			ctx := a.ctx
			a.forMessage(ctx, func() ui.Msg {
				return ui.ImagesFetched{Request: cmd, Images: a.loader.Fetch(ctx, cmd.URLs)}
			})
		case ui.After:
			a.after(cmd.Delay, func() { a.answer(cmd.Msg) })
		case ui.Watch:
			a.watch(cmd.Folder)
		case ui.OpenHandoff:
			a.outside(func() error { return openHandoff(a.block, a.scratch, cmd) }, "Could not hand it off: ")
		case ui.PopOut:
			a.outside(func() error { return popOut(a.block, cmd) }, "Could not open it: ")
		case ui.DraftDo:
			a.outside(func() error { return a.mail.draft(a.block, cmd) }, "Not done: ")
		case ui.CloseBlock:
			a.outside(func() error { return closeBlock(a.block) }, "Could not close it: ")
		case ui.OpenLink:
			go func() { a.answer(openLink(a.block, cmd)) }()
		case ui.Copy:
			// OSC 52, which Rex passes on to the clipboard of its clients.
			a.clipboard = fmt.Appendf(a.clipboard, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(cmd.Text)))
		default:
			a.queue(cmd)
		}
	}
}

// outside runs what asks something of Rex, and says so if it fails.
func (a *app) outside(f func() error, failed string) {
	go func() {
		if err := f(); err != nil {
			a.log.Printf("block %s: %v", a.block, err)
			a.answer(ui.Noted{Text: failed + term.Clean(err.Error(), ' ')})
		}
	}()
}

// watch replaces the watch of the block with one of folder, or with none. It
// starts after the commands queued before it, which may change the account.
func (a *app) watch(folder ui.FolderID) {
	a.stopWatch()
	if folder == "" {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	a.stopWatch = stop
	previous, answered := a.answered, make(chan struct{})
	a.answered = answered
	ready := make(chan func(context.Context, func(ui.Msg)), 1)
	go func() {
		defer close(answered)
		if previous != nil {
			<-previous
		}
		ready <- a.mail.watcher(folder)
	}()
	send := func(msg ui.Msg) {
		a.post(func() {
			// What was on its way when the watch was replaced is stale.
			if ctx.Err() == nil {
				a.update(msg)
			}
		})
	}
	a.running.Go(func() {
		select {
		case follow := <-ready:
			follow(ctx, send)
		case <-ctx.Done():
		}
	})
}

// forMessage runs f, and passes on its answer unless ctx has ended.
func (a *app) forMessage(ctx context.Context, f func() ui.Msg) {
	a.running.Go(func() {
		if msg := f(); ctx.Err() == nil {
			a.answer(msg)
		}
	})
}

func (a *app) answer(msg ui.Msg) {
	a.post(func() { a.update(msg) })
}

// queue puts a mail command behind those still running. The order matters: a
// message that is flagged and then unflagged must end up unflagged on the
// server, and a listing asked for after a move must not hold the message.
func (a *app) queue(cmd ui.Cmd) {
	var batch *readMarks
	mark, marking := cmd.(ui.SetFlag)
	marking = marking && mark.Flag == ui.FlagRead && mark.On
	a.mu.Lock()
	if marking && a.tail != nil && a.tail.cmds[0].Folder == mark.Folder {
		a.tail.cmds = append(a.tail.cmds, mark)
		a.mu.Unlock()
		return
	}
	if marking {
		batch = &readMarks{[]ui.SetFlag{mark}}
	}
	a.tail = batch // what is asked for now comes after all that was before
	a.mu.Unlock()

	if load, ok := cmd.(ui.LoadFolder); ok {
		a.listing.Store(int64(load.Gen))
	}
	var opened, counted int64
	switch cmd.(type) {
	case ui.OpenMessage, ui.OpenPlace:
		opened = a.opening.Add(1)
	case ui.LoadFolders:
		counted = a.counting.Add(1)
	}
	previous, answered := a.answered, make(chan struct{})
	a.answered = answered
	go func() {
		defer close(answered)
		if previous != nil {
			<-previous
		}
		switch cmd := cmd.(type) {
		case ui.LoadFolder:
			// A listing that a newer one replaces would only delay it.
			if int64(cmd.Gen) < a.listing.Load() {
				return
			}
		case ui.OpenMessage, ui.OpenPlace:
			// Likewise a message that another has been asked for after.
			if opened < a.opening.Load() {
				return
			}
		case ui.LoadFolders:
			// And the folders, which each change of a flag on the server asks
			// for.
			if counted < a.counting.Load() {
				return
			}
		}
		if batch == nil {
			if known := a.mail.known(cmd); known != nil {
				a.answer(known)
			}
			msg := a.mail.run(cmd)
			a.answer(msg)
			if listed, ok := msg.(ui.FoldersLoaded); ok && listed.Uncounted {
				count := a.mail.recount(listed)
				go func() {
					msg, current := count()
					a.post(func() {
						if current() {
							a.update(msg)
						}
					})
				}()
			}
			return
		}
		a.mu.Lock()
		if a.tail == batch {
			a.tail = nil
		}
		a.mu.Unlock()
		for _, msg := range a.mail.markRead(batch.cmds) {
			a.answer(msg)
		}
	}()
}

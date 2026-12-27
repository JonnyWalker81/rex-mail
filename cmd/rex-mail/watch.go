package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"rex-mail/internal/mail"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// watchDelay is how long a folder has to stay selected before it is watched.
// Moving down the folder list would otherwise sign in for each one passed.
const watchDelay = 300 * time.Millisecond

func (b *mailBackend) watcher(folder ui.FolderID) func(context.Context, func(ui.Msg)) {
	conn, epoch := b.conn, b.epoch
	return func(ctx context.Context, send func(ui.Msg)) {
		select {
		case <-time.After(watchDelay):
			// A folder of another account is replaced once folders arrive.
			if name, err := epoch.folder(folder); err == nil {
				watchFolder(ctx, conn, epoch, name, folder, send)
			}
		case <-ctx.Done():
		}
	}
}

// watchFolder tells send what happens to folder, which the server calls name,
// until ctx ends or the server refuses the watch. If conn is superseded, by
// another block's reload, it says that the mail changed, so that this block
// reloads too.
func watchFolder(ctx context.Context, conn *connection, e epoch, name string, folder ui.FolderID, send func(ui.Msg)) {
	stopped := func(err error) {
		send(ui.Watching{Folder: folder, State: ui.WatchOff, Why: "Live updates stopped. " + err.Error()})
	}
	live := func() {
		send(ui.Watching{Folder: folder, State: ui.WatchLive})
		// Anything may have happened while nobody was looking.
		send(ui.MailChanged{Folder: folder})
	}
	over, leave := conn.hear(name, func(event mail.Event) {
		switch event := event.(type) {
		case mail.Arrived, mail.Expunged:
			send(ui.MailChanged{Folder: folder})
		case mail.FlagsChanged:
			send(ui.FlagsSeen{Folder: folder, ID: e.messageID(event.ID),
				Unread: !event.Flags.Has(mail.Seen), Flagged: event.Flags.Has(mail.Flagged), Answered: event.Flags.Has(mail.Answered)})
		case mail.Lost:
			why := ""
			if event.Err != nil {
				why = "No live updates yet, ctrl+r tries again. " + term.Clean(event.Err.Error(), ' ')
			}
			send(ui.Watching{Folder: folder, State: ui.WatchReconnecting, Why: why})
		case mail.Reset:
			live()
		case mail.Ended:
			stopped(event.Err)
		}
	})
	defer leave()
	select {
	case <-ctx.Done():
	case <-over:
		if conn.superseded.Load() {
			send(ui.MailChanged{Folder: folder})
		}
	}
}

var errTooManyWatches = fmt.Errorf("%d other folders of this account are watched already", folderWatches)

// folderWatch is the watch of one folder, which the blocks that show it share.
// Its fields are guarded by the connection's hearing.
type folderWatch struct {
	stop  context.CancelFunc
	over  chan struct{} // closed when the watch has ended by itself
	tells map[int]func(mail.Event)
	count int        // of those that ever joined, to name them by
	state mail.Event // the latest Reset, Lost or Ended, nil before the first
}

// hear calls tell with what happens to a folder until leave is called. A Reset
// says that the watch is live from here on, and Lost that it is not. over is
// closed when nothing more will come.
func (c *connection) hear(folder string, tell func(mail.Event)) (over <-chan struct{}, leave func()) {
	c.hearing.Lock()
	defer c.hearing.Unlock()
	w := c.watches[folder]
	if w == nil {
		ctx, stop := context.WithCancel(context.Background())
		w = &folderWatch{stop: stop, over: make(chan struct{}), tells: map[int]func(mail.Event){}}
		if c.watches == nil {
			c.watches = map[string]*folderWatch{}
		}
		c.watches[folder] = w
		go c.follow(ctx, folder, w)
	}
	w.count++
	name := w.count
	w.tells[name] = tell
	if w.state != nil {
		tell(w.state)
	}
	return w.over, func() {
		c.hearing.Lock()
		defer c.hearing.Unlock()
		delete(w.tells, name)
		if len(w.tells) == 0 {
			w.stop()
			c.forget(folder, w)
		}
	}
}

// tell tells the blocks that show a folder what happened to it.
func (c *connection) tell(folder string, event mail.Event) {
	c.hearing.Lock()
	defer c.hearing.Unlock()
	if w := c.watches[folder]; w != nil {
		for _, tell := range w.tells {
			tell(event)
		}
	}
}

// forget has the next block to show folder start a watch. c.hearing is held.
func (c *connection) forget(folder string, w *folderWatch) {
	if c.watches[folder] == w {
		delete(c.watches, folder)
	}
}

// follow runs a watch until ctx ends or the server refuses it.
func (c *connection) follow(ctx context.Context, folder string, w *folderWatch) {
	tell := func(event mail.Event) {
		c.hearing.Lock()
		defer c.hearing.Unlock()
		switch event.(type) {
		case mail.Reset, mail.Lost, mail.Ended:
			w.state = event
		}
		for _, tell := range w.tells {
			tell(event)
		}
	}
	defer func() {
		c.hearing.Lock()
		defer c.hearing.Unlock()
		c.forget(folder, w)
		close(w.over)
	}()

	select {
	case c.slots <- struct{}{}:
	default:
		tell(mail.Ended{Err: errTooManyWatches})
		select {
		case c.slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
	}
	defer func() { <-c.slots }()

	events, err := openWatch(ctx, c,
		func() (<-chan mail.Event, error) { return c.backend.Watch(ctx, folder) },
		func(err error) { tell(mail.Lost{Err: err}) })
	if errors.Is(err, mail.ErrAuth) || errors.Is(err, mail.ErrNotFound) {
		tell(mail.Ended{Err: err})
	}
	if err != nil {
		return
	}
	tell(mail.Reset{})
	for event := range events {
		tell(event)
	}
}

// openWatch opens a watch on conn, trying again while the server cannot be
// reached and calling waiting before each new attempt. It gives up when ctx
// ends, when the server refuses, and with errOtherAccount when conn is
// superseded.
func openWatch(ctx context.Context, conn *connection, open func() (<-chan mail.Event, error), waiting func(error)) (<-chan mail.Event, error) {
	for delay := time.Second; ; delay = min(2*delay, time.Minute) {
		events, err := open()
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case conn.superseded.Load():
			return nil, errOtherAccount
		case err == nil, errors.Is(err, mail.ErrAuth), errors.Is(err, mail.ErrNotFound):
			return events, err
		}
		waiting(err)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

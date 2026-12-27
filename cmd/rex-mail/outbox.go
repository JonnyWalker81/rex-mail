package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"rex-mail/internal/compose"
	"rex-mail/internal/config"
	"rex-mail/internal/send"
	"rex-mail/internal/ui"
)

// settings is the compose table as it stands for a draft. One that cannot be
// read leaves the defaults.
func (o *outbox) settings(r *draftRecord) config.Compose {
	settings, err := config.ComposeSettings(r.Config)
	if err != nil {
		o.log.Printf("draft %s: %v", r.ID, err)
	}
	return settings
}

// attachable describes a file that can be attached. Its errors give the reason
// before the path, for a long path is cut off on screen.
func attachable(path string) (fs.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("write the whole path, from / or ~: %s", path)
	}
	// Opening a pipe would wait for ever.
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a file: %s", path)
	}
	if err == nil {
		var f *os.File
		if f, err = os.Open(path); err == nil {
			err = f.Close()
		}
	}
	var failed *fs.PathError
	if errors.As(err, &failed) {
		return nil, fmt.Errorf("%w: %s", failed.Err, path)
	}
	if err != nil {
		return nil, err
	}
	return info, nil
}

// outbox holds the messages that are being written, for all blocks of the
// plugin. It alone changes them, so that no two blocks can act on one, and each
// change is on disk before anything is done about it.
type outbox struct {
	log *log.Logger
	// launch opens a terminal beside block that runs argv.
	launch func(block string, argv []string) error
	// await is awaitEditor, but for tests.
	await func(pipe string, fresh bool) error
	// tls is what mail is sent with; nil, or nil from it, trusts the system's
	// roots.
	tls func() *tls.Config

	mu    sync.Mutex
	store draftStore // "" until a block names the state directory
	// lock is held for as long as the drafts are this process's to change. It is
	// nil while another rex-mail has them, and then they are only shown.
	lock *os.File
	// refused is why there is no lock.
	refused error
	closed  bool
	drafts  []*draftRecord
	members []*member // the blocks, oldest first
	conns   *connections
	// retry is the wait after the first failure to reach a server.
	retry time.Duration
	// longest is the most that the wait grows to.
	longest time.Duration
	// giveUp is how long a server may go on refusing a message for the time
	// being.
	giveUp time.Duration
	wake   chan struct{}
	stop   chan struct{}
	// waiting is a draft that no block has been shown yet: one of an earlier
	// run, or of a block of one message that has closed.
	waiting string
}

var (
	errNoStateDir = errors.New("Rex named no directory to keep drafts in")
	errClosed     = errors.New("the plugin is stopping")
	errHeld       = errors.New("Another rex-mail holds the outbox, so it can only be read here.")
	errClaimed    = errors.New(stopped)
)

// standBy is how often a rex-mail without the lock looks at the drafts again.
const standBy = 2 * time.Second

// join tells a block of the drafts until leave. The first block with a state
// directory brings in the drafts that were kept there.
func (o *outbox) join(stateDir string, m *member) (leave func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.members = append(o.members, m)
	if o.await == nil {
		o.await = awaitEditor
	}
	if o.log == nil {
		o.log = log.New(io.Discard, "", 0)
	}
	if o.launch == nil {
		o.launch = launchEditor
	}
	if o.store == "" && stateDir != "" {
		o.open(draftStore(filepath.Join(stateDir, "drafts")))
	}
	if len(o.drafts) > 0 {
		o.show(m)
	}
	if r := o.find(o.waiting); r != nil && r.State == stateReview {
		o.offer(r, "")
	}
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.members = slices.DeleteFunc(o.members, func(other *member) bool { return other == m })
		// The next block that can list a draft shows it, if none is there to.
		i := slices.IndexFunc(o.drafts, func(r *draftRecord) bool { return r.Block == m.block && r.State == stateReview })
		if m.alone && i >= 0 && !slices.ContainsFunc(o.members, func(other *member) bool { return !other.alone }) {
			o.waiting = o.drafts[i].ID
		}
	}
}

// open begins with the drafts in store: as the one that has them, or as one that
// shows what another does with them until that one ends. o.mu is held.
func (o *outbox) open(store draftStore) {
	o.store = store
	o.wake, o.stop = make(chan struct{}, 1), make(chan struct{})
	if o.retry == 0 {
		o.retry = 30 * time.Second
	}
	if o.longest == 0 {
		o.longest = 15 * time.Minute
	}
	if o.giveUp == 0 {
		o.giveUp = 24 * time.Hour
	}
	if !o.take() {
		o.look()
		go o.follow(o.stop)
	}
}

// take locks the drafts and goes on with them. o.mu is held.
func (o *outbox) take() bool {
	if o.lock, o.refused = o.store.lock(); o.refused != nil {
		return false
	}
	if err := o.store.sweep(); err != nil {
		o.log.Printf("drafts: %v", err)
	}
	drafts, err := o.store.load()
	if err != nil {
		o.log.Printf("drafts: %v", err)
	}
	o.drafts = drafts
	// An editor of an earlier run may still be open.
	for _, r := range drafts {
		r.known = o.read(r).Rev
		if r.State == stateSaving {
			r.State = stateReview // the append is asked for again, by hand
		}
		why := ""
		switch {
		case r.State == stateSending:
			why = stopped
		case r.State == stateQueued && r.Attempts == 0:
			why = interrupted
		}
		if why != "" {
			if err := o.update(r, func(r *draftRecord) { r.State, r.Built, r.Problem = stateReview, nil, why }); err != nil {
				o.log.Printf("draft %s: %v", r.ID, err)
				r.State, r.Problem = stateReview, why
			}
		}
		if r.State == stateEditing {
			go o.awaitDraft(r.ID, r.edits, false)
		} else if r.State == stateReview && o.waiting == "" {
			o.waiting = r.ID
		}
	}
	go o.run(o.stop)
	return true
}

// look loads the drafts of the rex-mail that has them. o.mu is held.
func (o *outbox) look() {
	// One that is just being written is there the next time.
	o.drafts, _ = o.store.load()
}

// follow shows what another rex-mail does with the drafts, and takes them over
// once it has ended.
func (o *outbox) follow(stop <-chan struct{}) {
	for {
		select {
		case <-time.After(standBy):
		case <-stop:
			return
		}
		o.mu.Lock()
		if o.closed {
			o.mu.Unlock()
			return
		}
		taken := o.take()
		if !taken {
			o.look()
		}
		o.publish()
		if r := o.find(o.waiting); taken && r != nil {
			o.offer(r, "")
		}
		o.mu.Unlock()
		if taken {
			return
		}
	}
}

// writable is why the drafts cannot be changed now, if they cannot. o.mu is held.
func (o *outbox) writable() error {
	switch {
	case o.closed:
		return errClosed
	case o.store == "":
		return errNoStateDir
	}
	return o.refused
}

func (o *outbox) find(id string) *draftRecord {
	i := slices.IndexFunc(o.drafts, func(r *draftRecord) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return o.drafts[i]
}

// create keeps a new draft.
func (o *outbox) create(r *draftRecord, text string) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.writable(); err != nil {
		return "", err
	}
	r.State, r.Created = stateReview, time.Now()
	if err := o.store.create(r, text); err != nil {
		return "", err
	}
	r.known = o.read(r).Rev
	o.drafts = append(o.drafts, r)
	o.publish()
	return r.ID, nil
}

// update changes a draft and keeps the change. o.mu is held.
func (o *outbox) update(r *draftRecord, change func(*draftRecord)) error {
	if err := o.writable(); err != nil {
		return err
	}
	next := *r
	change(&next)
	if err := o.store.save(&next); err != nil {
		return err
	}
	if r.Built != nil && next.Built == nil {
		o.store.removeMessage(r.ID)
	}
	*r = next
	return nil
}

// drop removes a draft. o.mu is held.
func (o *outbox) drop(r *draftRecord) error {
	if err := o.writable(); err != nil {
		return err
	}
	if err := o.store.remove(r.ID); err != nil {
		return err
	}
	o.drafts = slices.DeleteFunc(o.drafts, func(other *draftRecord) bool { return other == r })
	return nil
}

// close ends the outbox, for a test that starts the plugin again: what of it
// still runs changes nothing on disk, as after the process has gone.
func (o *outbox) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	if o.stop != nil {
		close(o.stop)
		o.stop = nil // close may be called again
	}
	if o.lock != nil {
		o.lock.Close()
		o.lock = nil
	}
}

func (o *outbox) tlsConfig() *tls.Config {
	if o.tls == nil {
		return nil
	}
	return o.tls()
}

var errChanged = errors.New("the draft changed on disk after you read it")

// send builds the message of a draft that the user has read as rev, and queues
// it, to go once the time to take it back is over. What is sent is that message:
// the draft is not read again. block hears what becomes of it.
func (o *outbox) send(id, block, rev string) error {
	o.mu.Lock()
	r := o.find(id)
	if r == nil || r.State != stateReview {
		o.mu.Unlock()
		return errors.New("that draft cannot be sent now")
	}
	if err := o.writable(); err != nil {
		o.mu.Unlock()
		return err
	}
	was, now := *r, o.read(r)
	o.mu.Unlock()
	var message send.Message
	err := now.invalid
	if rev != now.Rev || rev != was.known {
		err = errChanged
	}
	if err == nil {
		message, err = o.build(was, now.draft)
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if r = o.find(id); r == nil || r.State != stateReview {
		return errors.New("that draft cannot be sent now")
	}
	// The files that it attaches were read since.
	if err == nil && o.read(r).Rev != rev {
		err = errChanged
	}
	if err == nil {
		err = o.queue(r, block, now.content, message)
	}
	if err != nil {
		problem := whyNot(err, r.Account)
		if !errors.Is(err, errChanged) { // that shows by itself
			if err := o.update(r, func(r *draftRecord) { r.Problem = problem }); err != nil {
				o.log.Printf("draft %s: %v", id, err)
			}
		}
		o.publish()
		o.tell(block, ui.Noted{Text: "Not sent. " + problem})
		return nil
	}
	o.publish()
	o.poke()
	return nil
}

func (o *outbox) build(r draftRecord, draft compose.Draft) (send.Message, error) {
	account, mailbox, err := o.account(r)
	if err != nil {
		return send.Message{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	return send.Prepare(ctx, mailbox, account.Name, draft, o.settings(&r).MaxAttachments, time.Now())
}

// queue keeps the message to send of a draft. o.mu is held.
func (o *outbox) queue(r *draftRecord, block string, shown content, message send.Message) error {
	digest, err := o.store.writeMessage(r.ID, message.Raw)
	if err != nil {
		return err
	}
	shown.Envelope = message.Envelope
	wait := o.settings(r).Undo
	return o.update(r, func(r *draftRecord) {
		r.State, r.Block, r.Problem = stateQueued, block, ""
		r.NotBefore, r.Attempts, r.Deferred = time.Now().Add(wait), 0, time.Time{}
		r.Built = &builtMessage{Content: shown, Digest: digest}
	})
}

// sendNow ends the wait of a queued draft.
func (o *outbox) sendNow(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateQueued {
		return errors.New("that draft is not waiting to be sent")
	}
	if err := o.update(r, func(r *draftRecord) { r.NotBefore = time.Now() }); err != nil {
		return err
	}
	o.publish()
	o.poke()
	return nil
}

// check tells the blocks if something else has written to a draft under review.
func (o *outbox) check(id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateReview {
		return
	}
	if changed := o.read(r).Rev != r.known; changed != r.changed {
		r.changed = changed
		o.publish()
	}
}

// reread takes a draft as it is on disk now, to review. Its editor may still be
// open: what that writes later shows as a change.
func (o *outbox) reread(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateReview && r.State != stateEditing {
		return errors.New("that draft cannot be read again now")
	}
	if r.State == stateEditing {
		if err := o.update(r, func(r *draftRecord) { r.State, r.Template = stateReview, "" }); err != nil {
			return err
		}
		r.edits++
		go releaseEditor(o.store.path(id, pipeName))
	}
	r.known, r.changed = o.read(r).Rev, false
	o.publish()
	return nil
}

// undo takes a send back while it waits, and shows it in block.
func (o *outbox) undo(id, block string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateQueued {
		return errors.New("too late, it is on its way")
	}
	if err := o.update(r, func(r *draftRecord) { r.State, r.Block, r.Built = stateReview, block, nil }); err != nil {
		return err
	}
	o.publish()
	o.offer(r, "Not sent. The draft is kept.")
	return nil
}

// reachable tries at once what waits for an account that has just answered.
func (o *outbox) reachable(file, account string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, r := range o.drafts {
		if r.Config == file && r.Account == account && r.Attempts > 0 && (r.State == stateQueued || r.State == stateSent) {
			r.NotBefore = time.Now()
			o.poke()
		}
	}
}

// attachedSize is what the attachments of a draft hold together.
func (o *outbox) attachedSize(d compose.Draft, r draftRecord) int64 {
	total := int64(0)
	for _, a := range d.Attachments {
		if a.Path == "" {
			total += int64(r.Sizes[a.Part])
		} else if file, err := attachable(a.Path); err == nil {
			total += file.Size()
		}
	}
	return total
}

// discard throws a draft away.
func (o *outbox) discard(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	// A sent one that is stuck has nothing left to lose but its record.
	if r == nil || r.State != stateReview && r.State != stateQueued && !r.Stuck {
		return errors.New("that draft cannot be discarded now")
	}
	block := r.Block
	if err := o.drop(r); err != nil {
		return err
	}
	o.publish()
	o.tell(block, ui.Noted{Text: "Discarded."})
	return nil
}

// edit opens a draft in an editor beside block.
func (o *outbox) edit(id, block string) error {
	o.mu.Lock()
	r := o.find(id)
	if r == nil || r.State != stateReview && r.State != stateQueued {
		o.mu.Unlock()
		return errors.New("that draft cannot be edited now")
	}
	argv, pipe, err := o.editorFor(r, block)
	if err == nil {
		r.edits++
		o.publish()
	}
	edit := r.edits
	o.mu.Unlock()
	if err != nil {
		return err
	}
	go o.awaitDraft(id, edit, true)
	if err := o.launch(block, argv); err != nil {
		o.mu.Lock()
		if r := o.find(id); r != nil {
			// No editor came, so the draft is as it was.
			if r.Template != "" {
				err = errors.Join(err, o.drop(r))
			} else {
				err = errors.Join(err, o.update(r, func(r *draftRecord) { r.State = stateReview }))
			}
			o.publish()
		}
		o.mu.Unlock()
		releaseEditor(pipe)
		return err
	}
	return nil
}

// editorFor readies a draft for an editor and returns what to run. o.mu is
// held.
func (o *outbox) editorFor(r *draftRecord, block string) (argv []string, pipe string, err error) {
	if err := o.writable(); err != nil {
		return nil, "", err
	}
	settings, err := config.ComposeSettings(r.Config)
	if err != nil {
		return nil, "", err
	}
	pipe = o.store.path(r.ID, pipeName)
	if err := os.Remove(pipe); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		return nil, "", err
	}
	err = o.update(r, func(r *draftRecord) { r.State, r.Block, r.Built, r.Problem = stateEditing, block, nil, "" })
	argv = append([]string{"/bin/sh", "-c", editorShell, "rex-mail-editor", o.store.path(r.ID, textName), pipe}, settings.Editor...)
	return argv, pipe, err
}

func (o *outbox) awaitDraft(id string, edit int, fresh bool) {
	o.mu.Lock()
	pipe := o.store.path(id, pipeName)
	o.mu.Unlock()
	if err := o.await(pipe, fresh); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Whether the editor is done is not known, so nothing is discarded.
		o.log.Printf("draft %s: waiting for its editor: %v", id, err)
		if _, err := o.change(id, stateEditing, func(r *draftRecord) { r.State, r.Template = stateReview, "" }); err != nil {
			o.log.Printf("draft %s: %v", id, err)
		}
		return
	}
	o.editorDone(id, edit)
}

// editorDone takes a draft back from its editor. One that was never changed is
// discarded.
func (o *outbox) editorDone(id string, edit int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateEditing || r.edits != edit {
		return
	}
	os.Remove(o.store.path(id, pipeName))
	text, err := o.store.text(id)
	if err != nil {
		o.log.Printf("draft %s: %v", id, err)
		return
	}
	same := func(a, b string) bool { return strings.TrimRight(a, "\r\n") == strings.TrimRight(b, "\r\n") }
	// A saved draft that was only looked over may be sent as it is.
	if strings.TrimSpace(text) == "" || r.Template != "" && r.Replaces == nil && same(text, r.Template) {
		note := "The draft was not changed, so it is discarded."
		block := r.Block
		if err := o.drop(r); err != nil {
			o.log.Printf("draft %s: %v", id, err)
			return
		}
		o.publish()
		o.tell(block, ui.Noted{Text: note})
		return
	}
	if err := o.update(r, func(r *draftRecord) { r.State, r.Template = stateReview, "" }); err != nil {
		o.log.Printf("draft %s: %v", id, err)
		return
	}
	r.known, r.changed = o.read(r).Rev, false
	o.publish()
	o.offer(r, "")
}

// member is the block named, or else the oldest one that can list the drafts, or
// nil. o.mu is held.
func (o *outbox) member(block string) *member {
	i := slices.IndexFunc(o.members, func(m *member) bool { return m.block == block })
	if i < 0 {
		i = slices.IndexFunc(o.members, func(m *member) bool { return !m.alone })
	}
	if i < 0 {
		return nil
	}
	return o.members[i]
}

// tell tells the block named, or else another. o.mu is held.
func (o *outbox) tell(block string, msg ui.Msg) {
	if to := o.member(block); to != nil {
		to.tell(msg)
	} else if len(o.members) > 0 {
		o.members[0].tell(msg)
	}
}

// offer puts a draft before the user, with a note if there is something to say
// of it: in its block, or else in one that can list it, now or once there is
// one. A block of another message is no place for it. o.mu is held.
func (o *outbox) offer(r *draftRecord, note string) {
	to := o.member(r.Block)
	if to == nil {
		o.waiting = r.ID
		return
	}
	o.waiting = ""
	to.tell(ui.ShowDraft{ID: r.ID, Note: note})
}

// publish tells every block of the drafts. o.mu is held.
func (o *outbox) publish() { o.show(o.members...) }

// show tells blocks of the drafts, and which are their own. o.mu is held.
func (o *outbox) show(to ...*member) {
	items := make([]ui.Outgoing, len(o.drafts))
	for i, r := range o.drafts {
		items[i] = o.item(r)
	}
	for _, m := range to {
		own := slices.Clone(items)
		for i, r := range o.drafts {
			own[i].Here = r.Block == m.block
		}
		m.tell(ui.Outbox{Items: own})
	}
}

// signsIn is what has to be the same of an account for a draft of it to be
// sent: who signs in, and where.
func signsIn(a config.Account) string { return a.Username + " " + a.Addr() }

// launchEditor is launch for a Rex server.
func launchEditor(block string, argv []string) error {
	return rexDo(block, splitScript, map[string]any{"anchor": block, "command": argv})
}

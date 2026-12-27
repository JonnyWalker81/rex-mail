package main

import (
	"cmp"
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
	"rex-mail/internal/term"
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

// attachable is the size of a file that can be attached. Its errors give the
// reason before the path, for a long path is cut off on screen.
func attachable(path string) (int64, error) {
	if !filepath.IsAbs(path) {
		return 0, fmt.Errorf("write the whole path, from / or ~: %s", path)
	}
	// Opening a pipe would wait for ever.
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return 0, fmt.Errorf("not a file: %s", path)
	}
	if err == nil {
		var f *os.File
		if f, err = os.Open(path); err == nil {
			err = f.Close()
		}
	}
	var failed *fs.PathError
	if errors.As(err, &failed) {
		return 0, fmt.Errorf("%w: %s", failed.Err, path)
	}
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// previewLines is how much of a draft's body the review pane is given.
const previewLines = 40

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

	mu      sync.Mutex
	store   draftStore // "" until a block names the state directory
	closed  bool
	drafts  []*draftRecord
	members []*member // the blocks, oldest first
	conns   *connections
	// retry is the wait after the first failure to reach a server.
	retry time.Duration
	wake  chan struct{}
	stop  chan struct{}
	// waiting is a draft of an earlier run that no block has been shown yet.
	waiting string
}

var (
	errNoStateDir = errors.New("Rex named no directory to keep drafts in")
	errClosed     = errors.New("the plugin is stopping")
)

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
		m.tell(o.state())
	}
	if o.waiting != "" {
		m.tell(ui.ShowDraft{ID: o.waiting})
		o.waiting = ""
	}
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.members = slices.DeleteFunc(o.members, func(other *member) bool { return other == m })
	}
}

// open loads the drafts of an earlier run. An editor of one may still be open.
// o.mu is held.
func (o *outbox) open(store draftStore) {
	drafts, err := store.load()
	if err != nil {
		o.log.Printf("drafts: %v", err)
	}
	o.store, o.drafts = store, drafts
	for _, r := range drafts {
		if r.State == stateSaving {
			r.State = stateReview // the append is asked for again, by hand
		}
		if r.State == stateSending {
			if err := o.update(r, func(r *draftRecord) { r.State, r.Message, r.Problem = stateReview, nil, stopped }); err != nil {
				o.log.Printf("draft %s: %v", r.ID, err)
				r.State, r.Problem = stateReview, stopped
			}
		}
		if r.State == stateEditing {
			go o.awaitDraft(r.ID, false)
		} else if r.State == stateReview && o.waiting == "" {
			o.waiting = r.ID
		}
	}
	o.wake, o.stop = make(chan struct{}, 1), make(chan struct{})
	if o.retry == 0 {
		o.retry = 30 * time.Second
	}
	go o.run(o.stop)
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
	if o.store == "" {
		return "", errNoStateDir
	}
	r.State, r.Created = stateReview, time.Now()
	if err := o.store.create(r, text); err != nil {
		return "", err
	}
	o.drafts = append(o.drafts, r)
	o.publish()
	return r.ID, nil
}

// update changes a draft and keeps the change. o.mu is held.
func (o *outbox) update(r *draftRecord, change func(*draftRecord)) error {
	if o.closed {
		return errClosed
	}
	next := *r
	change(&next)
	if err := o.store.save(&next); err != nil {
		return err
	}
	*r = next
	return nil
}

// drop removes a draft. o.mu is held.
func (o *outbox) drop(r *draftRecord) error {
	if o.closed {
		return errClosed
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
}

func (o *outbox) tlsConfig() *tls.Config {
	if o.tls == nil {
		return nil
	}
	return o.tls()
}

// send queues a draft, to go once the time to take it back is over. block hears
// what becomes of it.
func (o *outbox) send(id, block string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r != nil && r.State == stateQueued {
		// Asked for again: now.
		if err := o.update(r, func(r *draftRecord) { r.NotBefore = time.Now() }); err != nil {
			return err
		}
		o.publish()
		o.poke()
		return nil
	}
	if r == nil || r.State != stateReview {
		return errors.New("that draft cannot be sent now")
	}
	text, err := o.store.text(id)
	if err != nil {
		return err
	}
	draft, err := compose.ParseText(text)
	if err == nil {
		err = draft.Validate()
	}
	if err != nil {
		return err
	}
	if o.item(r).Invalid != "" {
		return errors.New(o.item(r).Invalid)
	}
	wait := o.settings(r).Undo
	if err := o.update(r, func(r *draftRecord) {
		r.State, r.Block, r.NotBefore, r.Attempts, r.Message, r.Problem = stateQueued, block, time.Now().Add(wait), 0, nil, ""
	}); err != nil {
		return err
	}
	o.publish()
	o.poke()
	return nil
}

// undo takes a send back while it waits.
func (o *outbox) undo(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateQueued {
		return errors.New("too late, it is on its way")
	}
	if err := o.update(r, func(r *draftRecord) { r.State, r.Message = stateReview, nil }); err != nil {
		return err
	}
	o.publish()
	o.tell(r.Block, ui.Noted{Text: "Not sent. The draft is kept."})
	o.tell(r.Block, ui.ShowDraft{ID: id})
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
		} else if size, err := attachable(a.Path); err == nil {
			total += size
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
		o.publish()
	}
	o.mu.Unlock()
	if err != nil {
		return err
	}
	go o.awaitDraft(id, true)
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
	err = o.update(r, func(r *draftRecord) { r.State, r.Block, r.Message, r.Problem = stateEditing, block, nil, "" })
	argv = append([]string{"/bin/sh", "-c", editorShell, "rex-mail-editor", o.store.path(r.ID, textName), pipe}, settings.Editor...)
	return argv, pipe, err
}

func (o *outbox) awaitDraft(id string, fresh bool) {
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
	o.editorDone(id)
}

// editorDone takes a draft back from its editor. One that was never changed is
// discarded.
func (o *outbox) editorDone(id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateEditing {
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
	o.publish()
	o.returned(r)
}

// returned tells the block of a draft that it is back from its editor.
func (o *outbox) returned(r *draftRecord) {
	o.tell(r.Block, ui.ShowDraft{ID: r.ID})
}

// tell tells the block named, or else the oldest one. o.mu is held.
func (o *outbox) tell(block string, msg ui.Msg) {
	if len(o.members) == 0 {
		return
	}
	to := o.members[0]
	if i := slices.IndexFunc(o.members, func(m *member) bool { return m.block == block }); i >= 0 {
		to = o.members[i]
	}
	to.tell(msg)
}

// publish tells every block of the drafts. o.mu is held.
func (o *outbox) publish() {
	state := o.state()
	for _, m := range o.members {
		m.tell(state)
	}
}

// state is the drafts as the screen shows them. o.mu is held.
func (o *outbox) state() ui.Outbox {
	var out ui.Outbox
	for _, r := range o.drafts {
		out.Items = append(out.Items, o.item(r))
	}
	return out
}

func (o *outbox) item(r *draftRecord) ui.Outgoing {
	out := ui.Outgoing{ID: r.ID, State: ui.OutgoingState(r.State), Account: term.Clean(r.Account, ' '), Problem: term.Clean(r.Problem, ' '), Stuck: r.Stuck}
	if o.counting(r) {
		out.Wait = int(time.Until(r.NotBefore)/time.Second) + 1
	}
	text, err := o.store.text(r.ID)
	if err != nil {
		out.Invalid = err.Error()
		return out
	}
	draft, err := compose.ParseText(text)
	if err != nil {
		out.Invalid = term.Clean(err.Error(), ' ')
		return out
	}
	if err := draft.Validate(); err != nil {
		out.Invalid = term.Clean(err.Error(), ' ')
	}
	out.Warning = r.Warning
	list := func(addresses []string) string { return term.Clean(strings.Join(addresses, ", "), ' ') }
	out.From = list(formatted(draft.From))
	out.To, out.Cc, out.Bcc = list(formatted(draft.To...)), list(formatted(draft.Cc...)), list(formatted(draft.Bcc...))
	out.Subject = term.Clean(draft.Subject, ' ')
	total := int64(0)
	for _, a := range draft.Attachments {
		attached := ui.Attached{Name: term.Clean(a.Name, ' '), Size: -1}
		if a.Path == "" {
			if size, ok := r.Sizes[a.Part]; ok {
				attached.Size = int64(size)
			}
		} else {
			attached.Name = term.Clean(cmp.Or(a.Name, filepath.Base(a.Path)), ' ')
			size, err := attachable(a.Path)
			if err != nil {
				out.Invalid = term.Clean("Attachment: "+err.Error(), ' ')
			} else {
				attached.Size = size
			}
		}
		total += max(attached.Size, 0)
		out.Attachments = append(out.Attachments, attached)
	}
	if limit := o.settings(r).MaxAttachments; total > limit {
		out.Invalid = fmt.Sprintf("The attachments are larger than the %d MB allowed.", limit>>20)
	}
	lines := strings.Split(strings.TrimRight(draft.Body, "\n"), "\n")
	for _, line := range lines[:min(len(lines), previewLines)] {
		out.Preview = append(out.Preview, term.Clean(line, ' '))
	}
	return out
}

// signsIn is what has to be the same of an account for a draft of it to be
// sent: who signs in, and where.
func signsIn(a config.Account) string { return a.Username + " " + a.Addr() }

// launchEditor is launch for a Rex server.
func launchEditor(block string, argv []string) error {
	return rexDo(block, splitScript, map[string]any{"anchor": block, "command": argv})
}

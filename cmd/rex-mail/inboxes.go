package main

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/ui"
)

// movedSlack is how long before a watch starts mail may have been received and
// still count as new, for the server's clock and this one to differ by.
const movedSlack = 10 * time.Minute

// inboxes watches the inbox of every account while there is a block, one
// connection for each, and has Rex told once of each arrival of new mail.
type inboxes struct {
	// mark marks the tab of a block unread. nil marks none.
	mark func(session, block string) error
	log  *log.Logger

	mu      sync.Mutex
	members []*member // the blocks, oldest first
	watches map[accountKey]*inboxWatch

	pausedUntil time.Time // no tab is marked before then
	resume      *time.Timer
}

// member is a block that is told of the inboxes and the drafts. tell must not
// block.
type member struct {
	session, block string
	alone          bool // it shows one message, and has no list of the drafts
	tell           func(ui.Msg)
}

type inboxWatch struct {
	key   accountKey
	conn  *connection
	mode  config.NotifyMode
	since time.Time
	stop  context.CancelFunc

	refused bool // the server turned the watch away, and it is over

	// What was last heard. validity is 0 until something was.
	validity, lastUID uint32
	unread            int
	arrivals          uint64
}

func (c *connections) join(stateDir string, joined *member) (leave func()) {
	c.outbox.conns = c
	leaveOutbox := c.outbox.join(stateDir, joined)
	in := &c.inboxes
	in.mu.Lock()
	defer in.mu.Unlock()
	in.members = append(in.members, joined)
	if state := in.state(); len(state.Accounts) > 0 || !state.PausedUntil.IsZero() {
		joined.tell(state)
	}
	return func() {
		leaveOutbox()
		in.mu.Lock()
		defer in.mu.Unlock()
		in.members = slices.DeleteFunc(in.members, func(m *member) bool { return m == joined })
		if len(in.members) > 0 {
			return
		}
		// With no block there is no tab to mark.
		for _, w := range in.watches {
			w.stop()
		}
		clear(in.watches)
	}
}

// watchInboxes makes the watches match accounts, those that file now describes.
func (c *connections) watchInboxes(file string, accounts []config.Account) {
	conns := make([]*connection, len(accounts))
	for i := range accounts {
		conns[i] = c.to(file, accounts, i)
	}
	in := &c.inboxes
	in.mu.Lock()
	defer in.mu.Unlock()
	if len(in.members) == 0 {
		return
	}
	if in.watches == nil {
		in.watches = map[accountKey]*inboxWatch{}
	}
	listed := map[accountKey]bool{}
	for i, account := range accounts {
		if account.Unwatched {
			continue // and a watch that it had is stopped below
		}
		key := accountKey{file, account.Name}
		listed[key] = true
		w := in.watches[key]
		if w != nil && w.conn == conns[i] {
			w.mode = account.NewMail
			continue
		}
		if w != nil {
			w.stop()
		}
		in.start(key, conns[i], account.NewMail)
	}
	before := len(in.watches)
	maps.DeleteFunc(in.watches, func(key accountKey, w *inboxWatch) bool {
		gone := key.file == file && !listed[key]
		if gone {
			w.stop()
		}
		return gone
	})
	if len(in.watches) < before {
		in.publish()
	}
}

// answered goes on with what waits for the server of an account, now that it has
// answered a block.
func (c *connections) answered(key accountKey) {
	c.signedIn(key)
	c.outbox.reachable(key.file, key.name)
}

// signedIn starts the watch of an account again if the server had refused it,
// now that a block has signed in.
func (c *connections) signedIn(key accountKey) {
	in := &c.inboxes
	in.mu.Lock()
	defer in.mu.Unlock()
	if w := in.watches[key]; w != nil && w.refused {
		in.start(key, w.conn, w.mode)
	}
}

// start watches an inbox. in.mu is held.
func (in *inboxes) start(key accountKey, conn *connection, mode config.NotifyMode) {
	ctx, stop := context.WithCancel(context.Background())
	w := &inboxWatch{key: key, conn: conn, mode: mode, since: time.Now().Add(-movedSlack), stop: stop}
	in.watches[key] = w
	go in.follow(ctx, w)
}

func (in *inboxes) follow(ctx context.Context, w *inboxWatch) {
	events, err := openWatch(ctx, w.conn,
		func() (<-chan mail.Event, error) { return w.conn.backend.WatchInbox(ctx, "INBOX", w.since) },
		func(error) {})
	if errors.Is(err, mail.ErrAuth) || errors.Is(err, mail.ErrNotFound) {
		in.refused(w, err)
	}
	if err != nil {
		return
	}
	for event := range events {
		switch event := event.(type) {
		case mail.Inbox:
			in.heard(w, event)
		case mail.Ended:
			in.refused(w, event.Err)
		}
	}
}

func (in *inboxes) refused(w *inboxWatch, err error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	w.refused = true
	if in.log != nil {
		in.log.Printf("account %q: its inbox is not watched: %v", w.key.name, err)
	}
}

// heard takes in how an inbox stands. A message is new once: when it is unread,
// was received after the watch began, and its UID is above all seen before.
func (in *inboxes) heard(w *inboxWatch, now mail.Inbox) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.watches[w.key] != w {
		return
	}
	first := w.validity == 0
	arrived := false
	if now.UIDValidity == w.validity {
		arrived = slices.ContainsFunc(now.Recent, func(uid uint32) bool { return uid > w.lastUID })
		w.lastUID = max(w.lastUID, now.LastUID)
	} else {
		// What a renumbered folder holds cannot be told from what it held.
		w.validity, w.lastUID = now.UIDValidity, now.LastUID
	}
	if !first && !arrived && w.unread == now.Unread {
		return
	}
	w.unread = now.Unread
	if arrived {
		w.arrivals++
		if w.mode == config.NotifyMark && in.mark != nil && !time.Now().Before(in.pausedUntil) {
			// One block marks, however many there are.
			go in.markTab(*in.members[0])
		}
	}
	in.publish()
}

// pause holds the tab mark back until a time, or lets it through at once when
// until is zero. Mail that arrives meanwhile is never marked for.
func (c *connections) pause(until time.Time) {
	in := &c.inboxes
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.resume != nil {
		in.resume.Stop()
	}
	in.pausedUntil = until
	if !until.IsZero() {
		// The blocks are told again, to take the pause off their screens.
		in.resume = time.AfterFunc(time.Until(until), func() {
			in.mu.Lock()
			defer in.mu.Unlock()
			in.publish()
		})
	}
	in.publish()
}

// publish tells every block how the inboxes stand. in.mu is held.
func (in *inboxes) publish() {
	state := in.state()
	for _, m := range in.members {
		m.tell(state)
	}
}

func (in *inboxes) markTab(m member) {
	if err := in.mark(m.session, m.block); err != nil && in.log != nil {
		in.log.Printf("block %s: cannot mark its tab unread: %v", m.block, err)
	}
}

// state is what has been heard of the inboxes. in.mu is held.
func (in *inboxes) state() ui.Inboxes {
	accounts := map[string]ui.Inbox{}
	for key, w := range in.watches {
		if w.validity != 0 {
			accounts[key.name] = ui.Inbox{Unread: w.unread, Arrivals: w.arrivals}
		}
	}
	state := ui.Inboxes{Accounts: accounts}
	if time.Now().Before(in.pausedUntil) {
		state.PausedUntil = in.pausedUntil
	}
	return state
}

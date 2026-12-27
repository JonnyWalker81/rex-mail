package imap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
)

const (
	// flagWindow is how many of the newest messages have their flags watched.
	flagWindow = 500
	// maxFlagEvents is how many flag changes are told one by one. More become
	// a Reset.
	maxFlagEvents = 50
)

type timing struct {
	settle  time.Duration // from a first change to looking, to take in a burst
	reissue time.Duration // how long one IDLE lasts
	refresh time.Duration // the longest without looking while the server is silent
	probe   time.Duration // for the answer that shows the connection is alive
	poll    time.Duration // between NOOPs on a server without IDLE
	retry   time.Duration // before the first reconnect, then doubling
	maximum time.Duration // between reconnects
	command time.Duration // for the server to answer

	// Of calls, and signIn of watches too.
	signIn  time.Duration // to connect and sign in, once the password is known
	silence time.Duration // for a server that owes an answer to say nothing
	idle    time.Duration // without a word, after which a connection may have died
	wake    time.Duration // for one that may have to say something
}

var defaultTiming = timing{
	settle: 500 * time.Millisecond,
	// A connection that died without a word, as after sleep, shows only when
	// IDLE is renewed. reissue and probe keep that under two minutes.
	reissue: 90 * time.Second,
	refresh: 15 * time.Minute,
	probe:   20 * time.Second,
	poll:    time.Minute,
	retry:   time.Second,
	maximum: time.Minute,
	command: 2 * time.Minute,
	signIn:  15 * time.Second,
	silence: 20 * time.Second,
	idle:    30 * time.Second,
	wake:    5 * time.Second,
}

// Watch reports changes to folder over a connection of its own. It returns once
// changes are being noticed.
//
// New arrivals and removals are always told. Flag changes are told for the
// newest 500 messages. A dropped connection is told with Lost, reopened, and
// followed by a Reset.
// The watch ends with Ended if signing in is refused or the folder is gone.
func (b *Backend) Watch(ctx context.Context, folder string) (<-chan mail.Event, error) {
	return b.watch(ctx, folder, time.Time{})
}

// WatchInbox is Watch that reports the folder's unread mail instead of its
// changes. It too has a connection of its own.
func (b *Backend) WatchInbox(ctx context.Context, folder string, since time.Time) (<-chan mail.Event, error) {
	return b.watch(ctx, folder, since)
}

// watch is Watch when since is zero, and otherwise WatchInbox.
func (b *Backend) watch(ctx context.Context, folder string, since time.Time) (<-chan mail.Event, error) {
	if b.life.Err() != nil {
		return nil, errClosed
	}
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(b.life, func() { cancel(errClosed) })
	end := func() {
		stop()
		cancel(nil)
	}

	w, err := b.watchFolder(ctx, folder, since)
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("imap: %w", context.Cause(ctx))
		}
		end()
		return nil, err
	}
	events := make(chan mail.Event, 16)
	go func() {
		defer close(events)
		defer end()
		b.keepWatching(ctx, w, events)
	}()
	return events, nil
}

// keepWatching follows w, and replaces it when its connection fails.
func (b *Backend) keepWatching(ctx context.Context, w *watched, events chan<- mail.Event) {
	folder, since, delay := w.folder, w.since, b.timing.retry
	for {
		started := time.Now()
		w.follow(ctx, events)
		w.close()
		if !send(ctx, events, mail.Lost{}) {
			return
		}
		for _, l := range b.lanes() {
			l.dropIdle()
		}
		// A server that drops every new connection must not be hammered.
		if time.Since(started) > b.timing.maximum {
			delay = b.timing.retry
		}
		for w = nil; w == nil; {
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return
			}
			delay = min(2*delay, b.timing.maximum)
			var err error
			w, err = b.watchFolder(ctx, folder, since)
			if ctx.Err() == nil && (errors.Is(err, mail.ErrAuth) || errors.Is(err, mail.ErrNotFound)) {
				send(ctx, events, mail.Ended{Err: err})
				return
			}
		}
		if !send(ctx, events, mail.Reset{}) {
			w.close()
			return
		}
	}
}

// dropIdle closes the connection for calls, unless one is using it. What lost
// the watch its connection has likely taken that one too, and a call on a
// silently dead connection waits until its deadline.
func (l *lane) dropIdle() {
	select {
	case l.turn <- struct{}{}:
		l.drop()
		<-l.turn
	default:
	}
}

func send(ctx context.Context, events chan<- mail.Event, event mail.Event) bool {
	select {
	case events <- event:
		return true
	case <-ctx.Done():
		return false
	}
}

// watched is a folder selected on one connection, and what was last seen of it.
type watched struct {
	folder  string
	timing  timing
	session *session
	release func() bool // detaches the connection from the watch's context

	changed  chan struct{} // holds a token when the server has said something
	expunged atomic.Bool

	validity uint32
	lastUID  uint32
	flags    map[uint32]mail.Flags // of the newest messages, by UID

	since time.Time   // zero unless this is a WatchInbox
	inbox *mail.Inbox // as of the latest look of a WatchInbox
}

func (b *Backend) watchFolder(ctx context.Context, folder string, since time.Time) (*watched, error) {
	w := &watched{folder: folder, since: since, timing: b.timing, changed: make(chan struct{}, 1)}
	// What the server says only wakes the watch, which then asks what is there.
	// imapclient runs the Fetch handler on a goroutine of its own, so keeping
	// count from the responses would race.
	handler := &imapclient.UnilateralDataHandler{
		Mailbox: func(data *imapclient.UnilateralDataMailbox) {
			if data.NumMessages != nil {
				w.wake()
			}
		},
		Expunge: func(uint32) {
			w.expunged.Store(true)
			w.wake()
		},
		Fetch: func(message *imapclient.FetchMessageData) {
			// The connection stalls until the message is read.
			for message.Next() != nil {
			}
			w.wake()
		},
	}

	setup, cancel := context.WithTimeout(ctx, b.timing.command)
	defer cancel()
	s, err := b.connect(setup, handler)
	if err != nil {
		return nil, err
	}
	w.session = s
	w.release = context.AfterFunc(ctx, func() { s.conn.Close() })

	defer w.deadline(w.timing.command)()
	selected, err := selectFolder(s.client, folder, true)
	if err == nil {
		w.validity = selected.UIDValidity
		w.lastUID = max(uint32(selected.UIDNext), 1) - 1
		_, err = w.look() // what is there now is not news
	}
	if err != nil {
		w.close()
		if lost(err) {
			return nil, fmt.Errorf("%w: %w", mail.ErrOffline, err)
		}
		return nil, fmt.Errorf("imap: %w", err)
	}
	return w, nil
}

func (w *watched) close() {
	w.release()
	w.session.client.Close()
}

func (w *watched) wake() {
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

// deadline drops the connection if the server does not answer within d. The
// returned function calls it off.
func (w *watched) deadline(d time.Duration) func() bool {
	return time.AfterFunc(d, func() { w.session.conn.Close() }).Stop
}

// follow sends events until ctx ends or the connection fails.
func (w *watched) follow(ctx context.Context, events chan<- mail.Event) {
	// What a new connection found is news to a WatchInbox.
	if w.inbox != nil && !send(ctx, events, *w.inbox) {
		return
	}
	for {
		if err := w.wait(ctx); err != nil || ctx.Err() != nil {
			return
		}
		answered := w.deadline(w.timing.command)
		found, err := w.look()
		answered()
		if err != nil {
			return
		}
		for _, event := range found {
			if !send(ctx, events, event) {
				return
			}
		}
	}
}

// wait returns when it is time to look at the folder again.
func (w *watched) wait(ctx context.Context) error {
	if !w.session.client.Caps().Has(imap.CapIdle) {
		return w.poll(ctx)
	}
	refresh := time.After(w.timing.refresh)
	for {
		if look, err := w.idle(ctx, refresh); look || err != nil {
			return err
		}
	}
}

// idle runs one IDLE and reports whether it ended with a reason to look.
func (w *watched) idle(ctx context.Context, refresh <-chan time.Time) (look bool, err error) {
	client := w.session.client
	answered := w.deadline(w.timing.probe)
	idle, err := client.Idle()
	answered()
	if err != nil {
		return false, err
	}
	select {
	case <-w.changed:
		w.settle(ctx)
		look = true
	case <-refresh:
		look = true
	case <-time.After(w.timing.reissue):
	case <-client.Closed():
		look = true
	case <-ctx.Done():
		look = true
	}
	defer w.deadline(w.timing.probe)()
	if err := idle.Close(); err != nil {
		return false, err
	}
	return look, idle.Wait()
}

func (w *watched) poll(ctx context.Context) error {
	client := w.session.client
	ticker := time.NewTicker(w.timing.poll)
	defer ticker.Stop()
	for {
		select {
		case <-w.changed:
			w.settle(ctx)
			return nil
		case <-ticker.C:
			answered := w.deadline(w.timing.probe)
			err := client.Noop().Wait()
			answered()
			if err != nil {
				return err
			}
		case <-client.Closed():
			return io.ErrUnexpectedEOF
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (w *watched) settle(ctx context.Context) {
	select {
	case <-time.After(w.timing.settle):
	case <-w.session.client.Closed():
	case <-ctx.Done():
	}
}

// look asks the server what is in the folder and returns how that differs from
// the last look.
func (w *watched) look() ([]mail.Event, error) {
	// Anything said from here on calls for another look.
	select {
	case <-w.changed:
	default:
	}
	client := w.session.client

	newer := notDeleted()
	newer.UID = []imap.UIDSet{{{Start: imap.UID(w.lastUID + 1)}}} // "n:*"
	found, err := client.UIDSearch(newer, nil).Wait()
	if err != nil {
		return nil, err
	}
	arrived, last := 0, w.lastUID
	for _, uid := range found.AllUIDs() {
		// "n:*" includes the last message even when its UID is below n.
		if uint32(uid) > w.lastUID {
			arrived++
			last = max(last, uint32(uid))
		}
	}
	w.lastUID = last
	if !w.since.IsZero() {
		return w.lookAtInbox()
	}

	var messages []*imapclient.FetchMessageBuffer
	if selected := client.Mailbox(); selected != nil && selected.NumMessages > 0 {
		var newest imap.SeqSet
		newest.AddRange(max(selected.NumMessages, flagWindow)-flagWindow+1, selected.NumMessages)
		messages, err = client.Fetch(newest, &imap.FetchOptions{UID: true, Flags: true}).Collect()
		if err != nil {
			return nil, err
		}
	}

	// A message marked deleted, or no longer so, leaves or joins the listing as
	// an expunge would have it.
	relisted := w.expunged.Swap(false)
	flags := make(map[uint32]mail.Flags, len(messages))
	var changed []mail.Event
	for _, m := range messages {
		// An update sent unasked can be taken for the answer, and has no UID.
		if m.UID == 0 {
			w.wake()
			return news(relisted, arrived), nil
		}
		uid, now := uint32(m.UID), flagSet(m.Flags)
		switch before, ok := w.flags[uid]; {
		case !ok || before == now:
		case before.Has(mail.Deleted) != now.Has(mail.Deleted):
			relisted = true
		default:
			id := mail.MessageID{Folder: w.folder, UIDValidity: w.validity, UID: uid}
			changed = append(changed, mail.FlagsChanged{ID: id, Flags: now})
		}
		flags[uid] = now
	}
	w.flags = flags
	events := news(relisted, arrived)
	if len(changed) > maxFlagEvents {
		return append(events, mail.Reset{}), nil
	}
	return append(events, changed...), nil
}

// maxRecent is more unread mail than arrives between two looks.
const maxRecent = 500

// lookAtInbox asks for the unread mail, and which of it is recent.
func (w *watched) lookAtInbox() ([]mail.Event, error) {
	client := w.session.client
	unread := notDeleted()
	unread.NotFlag = append(unread.NotFlag, imap.FlagSeen)
	all, err := client.UIDSearch(unread, nil).Wait()
	if err != nil {
		return nil, err
	}
	inbox := mail.Inbox{UIDValidity: w.validity, LastUID: w.lastUID, Unread: len(all.AllUIDs())}

	// SINCE compares whole days in the server's zone, so it only narrows down
	// what to ask the times of.
	unread.Since = w.since.AddDate(0, 0, -1)
	recent, err := client.UIDSearch(unread, nil).Wait()
	if err != nil {
		return nil, err
	}
	if uids := recent.AllUIDs(); len(uids) > 0 {
		newest := imap.UIDSetNum(uids[max(len(uids)-maxRecent, 0):]...)
		messages, err := fetchWhole(client, newest, &imap.FetchOptions{UID: true, InternalDate: true},
			func(m *imapclient.FetchMessageBuffer) bool { return !m.InternalDate.IsZero() })
		if err != nil {
			return nil, err
		}
		for _, m := range messages {
			if m.UID != 0 && !m.InternalDate.Before(w.since) {
				inbox.Recent = append(inbox.Recent, uint32(m.UID))
			}
		}
	}
	w.inbox = &inbox
	return []mail.Event{inbox}, nil
}

// news is the events for what joined and left the folder.
func news(relisted bool, arrived int) []mail.Event {
	var events []mail.Event
	if relisted {
		events = append(events, mail.Expunged{})
	}
	if arrived > 0 {
		events = append(events, mail.Arrived{Count: arrived})
	}
	return events
}

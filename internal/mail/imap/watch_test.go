package imap_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
)

// watch watches INBOX with short waits. It fails the test if the watch leaves
// a goroutine or a connection behind.
func watch(t *testing.T, s *server, reissue, answer time.Duration) (*imap.Backend, <-chan mail.Event) {
	t.Helper()
	b := connect(t, s)
	imap.Hurry(b, reissue, answer)
	ctx, cancel := context.WithCancel(context.Background())
	events, err := b.Watch(ctx, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		ended(t, events)
		b.Close()
		gone(t, s)
	})
	return b, events
}

func next(t *testing.T, events <-chan mail.Event) mail.Event {
	t.Helper()
	select {
	case e, ok := <-events:
		if !ok {
			t.Fatal("the watch ended")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return nil
	}
}

func expect(t *testing.T, events <-chan mail.Event, want mail.Event) {
	t.Helper()
	if got := next(t, events); got != want {
		t.Fatalf("event = %#v, want %#v", got, want)
	}
}

// ended reads events until the channel closes.
func ended(t *testing.T, events <-chan mail.Event) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("the channel stayed open")
		}
	}
}

// gone waits until no client goroutine and no connection is left.
func gone(t *testing.T, s *server) {
	t.Helper()
	var stacks string
	for range 500 {
		buf := make([]byte, 1<<20)
		stacks = string(buf[:runtime.Stack(buf, true)])
		if s.live() == 0 && !strings.Contains(stacks, "imapclient.") && !strings.Contains(stacks, "mail/imap.(") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("%d connections and goroutines left:\n%s", s.live(), stacks)
}

// seeAll marks every message of INBOX read at once.
func seeAll(t *testing.T, s *server) {
	t.Helper()
	client, err := imapclient.DialInsecure(s.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Login(username, password).Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	seen := &goimap.StoreFlags{Op: goimap.StoreFlagsAdd, Silent: true, Flags: []goimap.Flag{goimap.FlagSeen}}
	if err := client.Store(goimap.SeqSet{{Start: 1}}, seen, nil).Close(); err != nil {
		t.Fatal(err)
	}
}

// appendOver delivers a message over a connection, as another client would.
func appendOver(t *testing.T, s *server, subject string) {
	t.Helper()
	client, err := imapclient.DialInsecure(s.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Login(username, password).Wait(); err != nil {
		t.Fatal(err)
	}
	message := strings.ReplaceAll(letter(subject), "\n", "\r\n")
	command := client.Append("INBOX", int64(len(message)), nil)
	command.Write([]byte(message))
	command.Close()
	if _, err := command.Wait(); err != nil {
		t.Fatal(err)
	}
}

func inbox(t *testing.T, b *imap.Backend) []mail.Summary {
	t.Helper()
	got, _, err := b.List(testContext(t), "INBOX", mail.Page{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// follows checks that each kind of change is reported.
func follows(t *testing.T, s *server, b *imap.Backend, events <-chan mail.Event) {
	t.Helper()
	appendOver(t, s, "new")
	expect(t, events, mail.Arrived{Count: 1})

	id := inbox(t, b)[0].ID
	if err := b.SetFlags(testContext(t), []mail.MessageID{id}, mail.Flagged, 0); err != nil {
		t.Fatal(err)
	}
	expect(t, events, mail.FlagsChanged{ID: id, Flags: mail.Flagged})

	s.create(t, "Away")
	if err := b.Move(testContext(t), id, "Away"); err != nil {
		t.Fatal(err)
	}
	expect(t, events, mail.Expunged{})
}

func TestWatchWithIdle(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.deliver(t, "INBOX", letter("old"))
	b, events := watch(t, s, time.Hour, time.Minute)
	follows(t, s, b, events)
	if !strings.Contains(s.received(), " IDLE\r\n") {
		t.Error("never sent IDLE")
	}
}

func TestWatchPollsWithoutIdle(t *testing.T) {
	s := startServer(t, serverConfig{said: func(s string) string { return strings.ReplaceAll(s, " IDLE", "") }})
	s.deliver(t, "INBOX", letter("old"))
	b, events := watch(t, s, time.Hour, time.Minute)
	follows(t, s, b, events)
	if heard := s.received(); strings.Contains(heard, "IDLE") || !strings.Contains(heard, "NOOP") {
		t.Errorf("want NOOP and no IDLE:\n%s", heard)
	}
}

func TestWatchEmptyFolderFilling(t *testing.T) {
	s := startServer(t, serverConfig{})
	_, events := watch(t, s, time.Hour, time.Minute)
	for range 5 {
		s.deliver(t, "INBOX", letter("burst"))
	}
	total, reports := 0, 0
	for total < 5 {
		arrived, ok := next(t, events).(mail.Arrived)
		if !ok {
			t.Fatalf("event = %#v", arrived)
		}
		total, reports = total+arrived.Count, reports+1
	}
	if total != 5 || reports > 2 {
		t.Errorf("%d messages in %d events", total, reports)
	}
}

func TestWatchManyFlagChanges(t *testing.T) {
	s := startServer(t, serverConfig{})
	for range 60 {
		s.deliver(t, "INBOX", letter("unread"))
	}
	_, events := watch(t, s, time.Hour, time.Minute)
	// One command over all of them, as another client's "mark all read" is.
	seeAll(t, s)
	expect(t, events, mail.Reset{})
}

func TestWatchRenewsIdle(t *testing.T) {
	s := startServer(t, serverConfig{})
	b, events := watch(t, s, 50*time.Millisecond, time.Minute)
	time.Sleep(300 * time.Millisecond)
	heard := s.received()
	if n := strings.Count(heard, " IDLE\r\n"); n < 3 {
		t.Errorf("%d IDLE commands", n)
	}
	// Renewing is cheap: the folder is not searched again while nothing happens.
	if n := strings.Count(heard, "UID SEARCH"); n != 1 {
		t.Errorf("%d searches", n)
	}
	follows(t, s, b, events)
}

func TestWatchReconnects(t *testing.T) {
	s := startServer(t, serverConfig{})
	_, events := watch(t, s, time.Hour, time.Minute)
	for range 2 {
		s.hangUp()
		expect(t, events, mail.Lost{})
		expect(t, events, mail.Reset{})
		s.deliver(t, "INBOX", letter("after"))
		expect(t, events, mail.Arrived{Count: 1})
	}
}

// A connection can die without a word. The end of IDLE then goes unanswered.
func TestWatchDropsASilentServer(t *testing.T) {
	s := startServer(t, serverConfig{said: func(s string) string {
		if strings.Contains(s, "IDLE completed") {
			return ""
		}
		return s
	}})
	_, events := watch(t, s, 50*time.Millisecond, 200*time.Millisecond)
	expect(t, events, mail.Lost{})
	expect(t, events, mail.Reset{})
}

func TestWatchEndsWhenTheFolderGoes(t *testing.T) {
	s := startServer(t, serverConfig{})
	_, events := watch(t, s, time.Hour, time.Minute)
	if err := s.user.Delete("INBOX"); err != nil {
		t.Fatal(err)
	}
	s.hangUp()
	expect(t, events, mail.Lost{})
	ending, ok := next(t, events).(mail.Ended)
	if !ok || !errors.Is(ending.Err, mail.ErrNotFound) {
		t.Errorf("event = %#v", ending)
	}
	ended(t, events)
}

func TestWatchStopsWhileNobodyReads(t *testing.T) {
	s := startServer(t, serverConfig{})
	b := connect(t, s)
	imap.Hurry(b, time.Hour, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	events, err := b.Watch(ctx, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		s.hangUp()
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	b.Close()
	gone(t, s)
	ended(t, events)
}

func TestCloseEndsAWatch(t *testing.T) {
	s := startServer(t, serverConfig{})
	b := connect(t, s)
	events, err := b.Watch(context.Background(), "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	ended(t, events)
	gone(t, s)
	if _, err := b.Watch(context.Background(), "INBOX"); !errors.Is(err, mail.ErrOffline) {
		t.Errorf("Watch after Close: %v", err)
	}
}

func TestWatchRefused(t *testing.T) {
	s := startServer(t, serverConfig{})
	for name, tt := range map[string]struct {
		folder string
		extra  []string
		want   error
	}{
		"no folder":      {"Gone", nil, mail.ErrNotFound},
		"wrong password": {"INBOX", []string{`password.command = ["echo", "wrong"]`}, mail.ErrAuth},
	} {
		if _, err := connect(t, s, tt.extra...).Watch(testContext(t), tt.folder); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := connect(t, s).Watch(cancelled, "INBOX"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	gone(t, s)
}

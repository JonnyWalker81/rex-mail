package imap_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
)

// list returns folder newest first.
func list(t *testing.T, b *imap.Backend, folder string) []mail.Summary {
	t.Helper()
	got, _, err := b.List(testContext(t), folder, mail.Page{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestFetch(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.deliver(t, "INBOX", letter("=?utf-8?q?Gr=C3=BC=C3=9Fe?="))
	s.deliver(t, "INBOX", letter("other"))
	b := connect(t, s)
	want := list(t, b, "INBOX")[1]

	got, err := b.Fetch(testContext(t), want.ID)
	if err != nil {
		t.Fatal(err)
	}
	if raw := strings.ReplaceAll(letter("=?utf-8?q?Gr=C3=BC=C3=9Fe?="), "\n", "\r\n"); string(got.Raw) != raw {
		t.Errorf("raw = %q, want %q", got.Raw, raw)
	}
	if got.ID != want.ID || got.Subject != "Grüße" || len(got.From) != 1 {
		t.Errorf("summary = %+v", got.Summary)
	}
	if list(t, b, "INBOX")[1].Flags.Has(mail.Seen) {
		t.Error("Fetch marked the message Seen")
	}
}

// interrupted is a server that tells of a change of flags just before it answers
// a FETCH that has what in it, the first times times.
func interrupted(t *testing.T, what string, times int32) *server {
	t.Helper()
	answer := regexp.MustCompile(`(?m)^\* 1 FETCH \(`)
	var told atomic.Int32
	return startServer(t, serverConfig{said: func(p string) string {
		at := answer.FindStringIndex(p)
		if at == nil || !strings.Contains(p[at[0]:], what) || told.Add(1) > times {
			return p
		}
		return p[:at[0]] + "* 1 FETCH (UID 1 FLAGS (\\Seen))\r\n" + p[at[0]:]
	}})
}

func TestFetchWhileFlagsChange(t *testing.T) {
	for _, tt := range []struct {
		times int32
		fails bool
	}{{1, false}, {2, false}, {100, true}} {
		s := interrupted(t, "BODY[]", tt.times)
		s.deliver(t, "INBOX", letter("a"))
		b := connect(t, s)
		id := list(t, b, "INBOX")[0].ID

		got, err := b.Fetch(testContext(t), id)
		if tt.fails {
			if err == nil || errors.Is(err, mail.ErrOffline) || !strings.Contains(err.Error(), "without its text") {
				t.Errorf("interrupted %d times: %d bytes, error %v", tt.times, len(got.Raw), err)
			}
			if n := s.connections(); n != 1 {
				t.Errorf("interrupted %d times: %d connections", tt.times, n)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if raw := strings.ReplaceAll(letter("a"), "\n", "\r\n"); string(got.Raw) != raw || got.Subject != "a" {
			t.Errorf("interrupted %d times: subject %q, raw %q", tt.times, got.Subject, got.Raw)
		}
	}
}

func TestListWhileFlagsChange(t *testing.T) {
	s := interrupted(t, "ENVELOPE", 1)
	s.deliver(t, "INBOX", letter("a"))
	if got := list(t, connect(t, s), "INBOX"); len(got) != 1 || got[0].Subject != "a" {
		t.Errorf("the list is %+v", got)
	}
}

func TestSearchForAttachmentsWhileFlagsChange(t *testing.T) {
	s := interrupted(t, "BODYSTRUCTURE", 1)
	s.deliver(t, "INBOX", "Subject: a\nMIME-Version: 1.0\nContent-Type: text/csv\nContent-Disposition: attachment; filename=a.csv\n\n1\n")
	got, _, err := connect(t, s).Search(testContext(t), "INBOX", mail.Query{HasAttachment: true}, mail.Page{Limit: 10})
	if err != nil || len(got) != 1 {
		t.Errorf("found %+v, %v", got, err)
	}
}

func TestWatchInboxWhileFlagsChange(t *testing.T) {
	s := interrupted(t, "INTERNALDATE", 1)
	s.deliver(t, "INBOX", letter("a"))
	events, err := connect(t, s).WatchInbox(testContext(t), "INBOX", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for event := range events {
		if got, ok := event.(mail.Inbox); ok {
			if len(got.Recent) != 1 {
				t.Errorf("the inbox is %+v", got)
			}
			return
		}
	}
	t.Error("no news of the inbox")
}

func TestSetFlags(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.create(t, "Other")
	s.deliver(t, "INBOX", letter("a"), goimap.FlagSeen)
	s.deliver(t, "INBOX", letter("b"), goimap.FlagSeen)
	s.deliver(t, "INBOX", letter("untouched"), goimap.FlagSeen)
	s.deliver(t, "Other", letter("c"), goimap.FlagSeen)
	b := connect(t, s)
	inbox := list(t, b, "INBOX")
	ids := []mail.MessageID{inbox[1].ID, inbox[2].ID, list(t, b, "Other")[0].ID}

	for _, id := range ids {
		if err := b.SetFlags(testContext(t), []mail.MessageID{id}, mail.Flagged|mail.Answered, mail.Seen); err != nil {
			t.Fatal(err)
		}
	}
	after := append(list(t, b, "INBOX"), list(t, b, "Other")...)
	want := []mail.Flags{mail.Seen, mail.Flagged | mail.Answered, mail.Flagged | mail.Answered, mail.Flagged | mail.Answered}
	for i, summary := range after {
		if summary.Flags != want[i] {
			t.Errorf("%s: flags %b, want %b", summary.Subject, summary.Flags, want[i])
		}
	}

	for _, id := range ids {
		if err := b.SetFlags(testContext(t), []mail.MessageID{id}, 0, mail.Flagged); err != nil {
			t.Fatal(err)
		}
	}
	if got := list(t, b, "Other")[0].Flags; got != mail.Answered {
		t.Errorf("after removing only: %b", got)
	}
}

func TestMove(t *testing.T) {
	for name, caps := range map[string][]goimap.Cap{
		"MOVE":    allCaps,
		"UIDPLUS": {goimap.CapUIDPlus},
	} {
		t.Run(name, func(t *testing.T) {
			s := startServer(t, serverConfig{caps: caps})
			s.create(t, "Archive")
			s.deliver(t, "INBOX", letter("stays"))
			s.deliver(t, "INBOX", letter("goes"), goimap.FlagFlagged)
			s.deliver(t, "INBOX", letter("marked earlier"), goimap.FlagDeleted)
			b := connect(t, s)
			goes := list(t, b, "INBOX")[0].ID

			if err := b.Move(testContext(t), goes, "Archive"); err != nil {
				t.Fatal(err)
			}
			if got := subjects(list(t, b, "INBOX")); !slices.Equal(got, []string{"stays"}) {
				t.Errorf("source = %q", got)
			}
			moved := list(t, b, "Archive")
			if !slices.Equal(subjects(moved), []string{"goes"}) || moved[0].Flags != mail.Flagged {
				t.Errorf("destination = %+v", moved)
			}
			if _, err := b.Fetch(testContext(t), goes); !errors.Is(err, mail.ErrNotFound) {
				t.Errorf("fetching the old ID: %v, want ErrNotFound", err)
			}
			// Already gone, so there is nothing to do.
			if err := b.Move(testContext(t), goes, "Archive"); err != nil {
				t.Errorf("moving it again: %v", err)
			}
			if err := b.SetFlags(testContext(t), []mail.MessageID{goes}, mail.Seen, 0); err != nil {
				t.Errorf("flagging it: %v", err)
			}
			if got := list(t, b, "Archive"); len(got) != 1 {
				t.Errorf("destination after the second move = %q", subjects(got))
			}
		})
	}
}

func TestMoveWithoutUIDPlusLeavesOriginalsMarked(t *testing.T) {
	s := startServer(t, serverConfig{caps: []goimap.Cap{}})
	s.create(t, "Archive")
	s.deliver(t, "INBOX", letter("goes"))
	s.deliver(t, "INBOX", letter("marked earlier"), goimap.FlagDeleted)
	b := connect(t, s)

	if err := b.Move(testContext(t), list(t, b, "INBOX")[0].ID, "Archive"); err != nil {
		t.Fatal(err)
	}
	// Both originals are still there, marked, and so not listed.
	if inbox := list(t, b, "INBOX"); len(inbox) != 0 {
		t.Errorf("source = %+v", inbox)
	}
	if got := subjects(list(t, b, "Archive")); !slices.Equal(got, []string{"goes"}) {
		t.Errorf("destination = %q", got)
	}
}

func TestMoveToMissingFolder(t *testing.T) {
	for name, caps := range map[string][]goimap.Cap{"MOVE": allCaps, "COPY": {goimap.CapUIDPlus}} {
		t.Run(name, func(t *testing.T) {
			s := startServer(t, serverConfig{caps: caps})
			s.deliver(t, "INBOX", letter("a"))
			b := connect(t, s)

			err := b.Move(testContext(t), list(t, b, "INBOX")[0].ID, "Nope")
			if !errors.Is(err, mail.ErrNotFound) {
				t.Errorf("err = %v, want ErrNotFound", err)
			}
			if got := list(t, b, "INBOX"); len(got) != 1 || got[0].Flags != 0 {
				t.Errorf("source = %+v", got)
			}
		})
	}
}

// cutAfterCopy drops the connection once a COPY is done, so the client never
// hears about it.
type cutAfterCopy struct {
	imapserver.SessionIMAP4rev2
	cut func()
}

func (c cutAfterCopy) Copy(set goimap.NumSet, dest string) (*goimap.CopyData, error) {
	data, err := c.SessionIMAP4rev2.Copy(set, dest)
	c.cut()
	return data, err
}

func TestInterruptedCopyIsNotRepeated(t *testing.T) {
	var s *server
	s = startServer(t, serverConfig{
		caps: []goimap.Cap{goimap.CapUIDPlus},
		wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
			return cutAfterCopy{inner, func() { s.hangUp() }}
		},
	})
	s.create(t, "Archive")
	s.deliver(t, "INBOX", letter("a"))
	b := connect(t, s)

	err := b.Move(testContext(t), list(t, b, "INBOX")[0].ID, "Archive")
	if !errors.Is(err, mail.ErrOffline) {
		t.Errorf("err = %v, want ErrOffline", err)
	}
	if got := list(t, b, "Archive"); len(got) != 1 {
		t.Errorf("destination holds %d copies", len(got))
	}
}

func TestChangesAfterTheConnectionDropped(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.create(t, "Archive")
	s.deliver(t, "INBOX", letter("a"))
	b := connect(t, s)
	id := list(t, b, "INBOX")[0].ID

	s.hangUp()
	if err := b.SetFlags(testContext(t), []mail.MessageID{id}, mail.Seen, 0); err != nil {
		t.Fatal(err)
	}
	s.hangUp()
	if err := b.Move(testContext(t), id, "Archive"); err != nil {
		t.Fatal(err)
	}
	if got := list(t, b, "Archive"); len(got) != 1 || got[0].Flags != mail.Seen {
		t.Errorf("destination = %+v", got)
	}
}

func TestStaleIDs(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.create(t, "Work")
	s.create(t, "Archive")
	s.deliver(t, "Work", letter("old"))
	b := connect(t, s)
	id := list(t, b, "Work")[0].ID

	// A recreated folder reuses the UIDs under a new UIDVALIDITY.
	if err := s.user.Delete("Work"); err != nil {
		t.Fatal(err)
	}
	s.create(t, "Work")
	s.deliver(t, "Work", letter("new"))

	_, fetchErr := b.Fetch(testContext(t), id)
	for name, err := range map[string]error{
		"Fetch":    fetchErr,
		"SetFlags": b.SetFlags(testContext(t), []mail.MessageID{id}, mail.Seen, 0),
		"Move":     b.Move(testContext(t), id, "Archive"),
	} {
		if !errors.Is(err, mail.ErrStale) {
			t.Errorf("%s: %v, want ErrStale", name, err)
		}
	}
	if got := list(t, b, "Work"); len(got) != 1 || got[0].Flags != 0 {
		t.Errorf("the new message was changed: %+v", got)
	}
}

func TestZeroUIDNamesNothing(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.create(t, "Archive")
	s.deliver(t, "INBOX", letter("newest"))
	b := connect(t, s)
	id := list(t, b, "INBOX")[0].ID
	id.UID = 0

	if err := b.Move(testContext(t), id, "Archive"); !errors.Is(err, mail.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if got := list(t, b, "INBOX"); len(got) != 1 {
		t.Errorf("source = %+v", got)
	}
}

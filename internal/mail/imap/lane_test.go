package imap_test

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"rex-mail/internal/devimap"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
)

func TestAListReachesDownToAMessage(t *testing.T) {
	s := startServer(t, serverConfig{})
	for i := 1; i <= 9; i++ {
		var flags []goimap.Flag
		if i == 4 || i == 8 {
			flags = []goimap.Flag{goimap.FlagDeleted}
		}
		s.deliver(t, "INBOX", letter(strconv.Itoa(i)), flags...)
	}
	b := connect(t, s)
	validity := list(t, b, "INBOX")[0].ID.UIDValidity
	for name, tt := range map[string]struct {
		through mail.MessageID
		want    string
	}{
		"further down":    {mail.MessageID{UIDValidity: validity, UID: 3}, "9 7 6 5 3"},
		"on the page":     {mail.MessageID{UIDValidity: validity, UID: 9}, "9 7"},
		"not there":       {mail.MessageID{UIDValidity: validity, UID: 77}, "9 7"},
		"renumbered":      {mail.MessageID{UIDValidity: validity + 1, UID: 3}, "9 7"},
		"nothing told of": {mail.MessageID{}, "9 7"},
	} {
		page := mail.Page{Limit: 2, Through: tt.through}
		got, total, err := b.List(testContext(t), "INBOX", page)
		if err != nil || total != 7 || strings.Join(subjects(got), " ") != tt.want {
			t.Errorf("%s: %q of %d, %v, want %s of 7", name, subjects(got), total, err, tt.want)
		}
		got, total, err = b.Search(testContext(t), "INBOX", mail.Query{From: "ann"}, page)
		if err != nil || total != 7 || strings.Join(subjects(got), " ") != tt.want {
			t.Errorf("%s, searched: %q of %d, %v, want %s of 7", name, subjects(got), total, err, tt.want)
		}
	}
}

// mute is a server that takes commands and says nothing, while silent is set.
func mute(silent *atomic.Bool) serverConfig {
	return serverConfig{wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session { return muted{inner, silent} }}
}

type muted struct {
	imapserver.SessionIMAP4rev2
	silent *atomic.Bool
}

func (m muted) Select(name string, options *goimap.SelectOptions) (*goimap.SelectData, error) {
	for m.silent.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	return m.SessionIMAP4rev2.Select(name, options)
}

func (m muted) Login(username, password string) error {
	for m.silent.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	return m.SessionIMAP4rev2.Login(username, password)
}

func TestAServerThatStopsAnsweringIsGivenUpOn(t *testing.T) {
	var silent atomic.Bool
	s := startServer(t, mute(&silent))
	t.Cleanup(func() { silent.Store(false) })
	b := connect(t, s)
	imap.Hurry(b, time.Minute, 200*time.Millisecond)
	list(t, b, "INBOX")

	silent.Store(true)
	_, _, err := b.List(testContext(t), "INBOX", mail.Page{Limit: 1})
	if !errors.Is(err, mail.ErrOffline) || !strings.Contains(err.Error(), "gave no answer") {
		t.Errorf("err = %v, want ErrOffline that says so", err)
	}
	silent.Store(false)
	list(t, b, "INBOX")
}

// full turns away sign-ins while more than limit are signed in.
type full struct {
	imapserver.SessionIMAP4rev2
	open  *atomic.Int32
	limit int32
}

func (f full) Login(username, password string) error {
	if f.open.Add(1) > f.limit {
		return &goimap.Error{Type: goimap.StatusResponseTypeNo, Code: goimap.ResponseCodeAlert, Text: "Too many simultaneous connections. (Failure)"}
	}
	return f.SessionIMAP4rev2.Login(username, password)
}

func TestCountsShareTheMainConnectionWhenNoOtherIsToBeHad(t *testing.T) {
	var open atomic.Int32
	s := startServer(t, serverConfig{wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
		return full{inner, &open, 1}
	}})
	s.deliver(t, "INBOX", letter("one"))
	b := connect(t, s)
	b.SeparateCounts()
	names, err := b.FolderNames(testContext(t))
	if err != nil || len(names) != 1 {
		t.Fatalf("names %v, %v", names, err)
	}
	folders, err := b.Folders(testContext(t))
	if err != nil || len(folders) != 1 || folders[0].Unread != 1 {
		t.Errorf("folders %v, %v", folders, err)
	}

	// It is no reason to doubt the password.
	other := connect(t, s)
	if _, err := other.FolderNames(testContext(t)); !errors.Is(err, mail.ErrOffline) || errors.Is(err, mail.ErrAuth) {
		t.Errorf("err = %v, want ErrOffline", err)
	}
}

func TestACallTellsWhatItWaitsFor(t *testing.T) {
	s := startServer(t, serverConfig{})
	var told []string
	ctx := mail.WithProgress(testContext(t), func(what string) { told = append(told, what) })
	if _, _, err := connect(t, s).List(ctx, "INBOX", mail.Page{Limit: 1}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"the password", "127.0.0.1 to sign in", "127.0.0.1 to list the messages"} {
		if !slices.Contains(told, want) {
			t.Errorf("%q is not in %q", want, told)
		}
	}
}

func TestAConnectionThatDiedWhileIdleIsSoonReplaced(t *testing.T) {
	s, err := devimap.StartFar("127.0.0.1:0", devimap.Far{Messages: 3, Folders: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b := imap.New(account(t, s.Addr(), `email = "dev@example.org"`, `password.command = ["echo", "dev-password"]`), nil)
	defer b.Close()
	imap.Doze(b, 100*time.Millisecond)
	for range 2 {
		if got := list(t, b, "INBOX"); len(got) != 3 {
			t.Errorf("%d messages", len(got))
		}
	}
	s.Mute()
	began := time.Now()
	if got := list(t, b, "INBOX"); len(got) != 3 || time.Since(began) > 5*time.Second {
		t.Errorf("%d messages after %s", len(got), time.Since(began))
	}
}

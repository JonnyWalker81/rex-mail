package imap_test

import (
	"slices"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
)

// otherClient is another client, with INBOX selected.
func otherClient(t *testing.T, s *server) *imapclient.Client {
	t.Helper()
	client, err := imapclient.DialInsecure(s.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if err := client.Login(username, password).Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	return client
}

// Without MOVE and UIDPLUS a move can only mark the original \Deleted.
func TestAMovedMessageIsGoneWithoutMoveOrUIDPlus(t *testing.T) {
	s := startServer(t, serverConfig{caps: []goimap.Cap{}})
	s.create(t, "Archive")
	s.deliver(t, "INBOX", letter("goes"))
	s.deliver(t, "INBOX", letter("stays"))
	s.deliver(t, "INBOX", letter("marked earlier"), goimap.FlagDeleted, goimap.FlagSeen)
	b := connect(t, s)

	if err := b.Move(testContext(t), list(t, b, "INBOX")[1].ID, "Archive"); err != nil {
		t.Fatal(err)
	}

	listed, total, err := b.List(testContext(t), "INBOX", mail.Page{Limit: 10})
	if err != nil || total != 1 || !slices.Equal(subjects(listed), []string{"stays"}) {
		t.Errorf("listed %q of %d, %v", subjects(listed), total, err)
	}
	for name, query := range map[string]mail.Query{"text": {Text: []string{"Hello"}}, "unread": {Unread: true}} {
		found, total, err := b.Search(testContext(t), "INBOX", query, mail.Page{Limit: 10})
		if err != nil || total != 1 || !slices.Equal(subjects(found), []string{"stays"}) {
			t.Errorf("%s search found %q of %d, %v", name, subjects(found), total, err)
		}
	}
	folders, err := b.Folders(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if f.Name == "INBOX" && f.Unread != 1 {
			t.Errorf("%d unread, want only the one that stays", f.Unread)
		}
	}
	if got := subjects(list(t, b, "Archive")); !slices.Equal(got, []string{"goes"}) {
		t.Errorf("destination = %q", got)
	}
	// Nothing was expunged, which would take "marked earlier" with it.
	messages, err := otherClient(t, s).Fetch(goimap.SeqSet{{Start: 1}}, &goimap.FetchOptions{Flags: true}).Collect()
	if err != nil || len(messages) != 3 {
		t.Errorf("%d messages are on the server, %v", len(messages), err)
	}
}

func TestWatchTreatsAMessageMarkedDeletedAsGone(t *testing.T) {
	s := startServer(t, serverConfig{caps: []goimap.Cap{}})
	s.deliver(t, "INBOX", letter("a"))
	_, events := watch(t, s, time.Hour, time.Minute)
	other := otherClient(t, s)
	mark := func(op goimap.StoreFlagsOp) {
		t.Helper()
		flags := &goimap.StoreFlags{Op: op, Silent: true, Flags: []goimap.Flag{goimap.FlagDeleted}}
		if err := other.Store(goimap.SeqSetNum(1), flags, nil).Close(); err != nil {
			t.Fatal(err)
		}
	}
	mark(goimap.StoreFlagsAdd)
	expect(t, events, mail.Expunged{})
	mark(goimap.StoreFlagsDel)
	expect(t, events, mail.Expunged{}) // it is listed again

	s.deliver(t, "INBOX", letter("arrives deleted"), goimap.FlagDeleted)
	s.deliver(t, "INBOX", letter("arrives"))
	expect(t, events, mail.Arrived{Count: 1})
}

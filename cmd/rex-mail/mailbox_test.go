package main

import (
	"context"
	"testing"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
)

// Not every folder on screen is watched, and what the outbox does shows in it
// all the same.
func TestWhatIsFiledIsToldOfInAFolderThatIsNotWatched(t *testing.T) {
	_, configFile := devServer(t)
	accounts, err := config.Load(configFile)
	if err != nil {
		t.Fatal(err)
	}
	conn := (&connections{}).to(configFile, accounts, 0)
	defer conn.backend.Close()
	for range folderWatches {
		conn.slots <- struct{}{}
	}
	heard := make(chan mail.Event, 16)
	_, leave := conn.hear("INBOX", func(e mail.Event) { heard <- e })
	defer leave()
	if _, off := (<-heard).(mail.Ended); !off {
		t.Fatal("it is watched")
	}
	list := func() []mail.Summary {
		t.Helper()
		found, total, err := conn.backend.List(context.Background(), "INBOX", mail.Page{Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		conn.known.setList("INBOX", listing{found, total})
		return found
	}

	outbox := &outbox{conns: &connections{open: map[accountKey]*connection{{configFile, accounts[0].Name}: conn}}}
	_, box, err := outbox.account(draftRecord{Config: configFile, Account: accounts[0].Name, Identity: signsIn(accounts[0])})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before := list()
	answered := before[0]
	if err := box.SetFlags(ctx, []mail.MessageID{answered.ID}, mail.Answered, 0); err != nil {
		t.Fatal(err)
	}
	if e, ok := (<-heard).(mail.FlagsChanged); !ok || e.ID != answered.ID || e.Flags != answered.Flags|mail.Answered {
		t.Errorf("heard %+v", e)
	}
	if known, _ := conn.known.list("INBOX"); !known.summaries[0].Flags.Has(mail.Answered) {
		t.Error("what is known lacks the flag")
	}
	if err := box.Append(ctx, "INBOX", []byte("Subject: filed\r\n\r\nx\r\n"), mail.Seen); err != nil {
		t.Fatal(err)
	}
	if e, ok := (<-heard).(mail.Arrived); !ok {
		t.Errorf("heard %+v", e)
	}
	if known, ok := conn.known.list("INBOX"); ok {
		t.Errorf("a list without the message is still known: %+v", known)
	}
	after := list()
	if err := box.Remove(ctx, after[0].ID); err != nil {
		t.Fatal(err)
	}
	if e, ok := (<-heard).(mail.Expunged); !ok {
		t.Errorf("heard %+v", e)
	}
	if known, _ := conn.known.list("INBOX"); len(known.summaries) != len(before) || known.total != len(before) {
		t.Errorf("%d of %d known, want %d", len(known.summaries), known.total, len(before))
	}
}

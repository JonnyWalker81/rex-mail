package imap_test

import (
	"errors"
	"testing"

	"rex-mail/internal/mail"
)

func TestAppendFilesOneCopyWithItsFlags(t *testing.T) {
	s := startServer(t, serverConfig{})
	backend := connect(t, s)
	ctx := testContext(t)
	raw := []byte("From: me@example.org\r\nSubject: kept\r\n\r\nbody\r\n")
	if err := backend.Append(ctx, "INBOX", raw, mail.Seen|mail.Draft); err != nil {
		t.Fatal(err)
	}
	// Also after the server has dropped the idle connection.
	s.hangUp()
	if err := backend.Append(ctx, "INBOX", raw, mail.Seen); err != nil {
		t.Fatal(err)
	}
	list, total, err := backend.List(ctx, "INBOX", mail.Page{Limit: 10})
	if err != nil || total != 2 {
		t.Fatalf("%d messages, %v", total, err)
	}
	if !list[1].Flags.Has(mail.Seen|mail.Draft) || list[0].Flags != mail.Seen {
		t.Errorf("flags %v, %v", list[1].Flags, list[0].Flags)
	}
	message, err := backend.Fetch(ctx, list[0].ID)
	if err != nil || string(message.Raw) != string(raw) {
		t.Errorf("%q, %v", message.Raw, err)
	}

	if err := backend.Append(ctx, "Nowhere", raw, 0); !errors.Is(err, mail.ErrNotFound) {
		t.Errorf("missing folder: %v", err)
	}
}

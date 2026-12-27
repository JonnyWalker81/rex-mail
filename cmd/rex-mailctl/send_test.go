package main

import (
	"bytes"
	"context"
	netmail "net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/compose"
	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
	"rex-mail/internal/render"
)

const received = "From: Ada <ada@example.org>\r\nTo: dev@example.org, Bob <bob@example.org>\r\nCc: carol@example.org\r\n" +
	"Subject: Engines\r\nDate: Sun, 01 Mar 2026 09:00:00 +0000\r\nMessage-ID: <two@example.org>\r\nReferences: <one@example.org>\r\n" +
	"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
	"--b\r\nContent-Type: text/plain\r\n\r\nShall we meet?\r\n" +
	"--b\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=plan.pdf\r\n\r\n%PDF made up\r\n--b--\r\n"

// deliveredTo puts a message in the dev account's inbox and reads it as the
// block would, ready to be answered.
func deliveredTo(t *testing.T, path string) (compose.Original, *imap.Backend) {
	t.Helper()
	accounts, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	backend := imap.New(accounts[0], nil)
	t.Cleanup(func() { backend.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	if err := backend.Append(ctx, "INBOX", []byte(received), 0); err != nil {
		t.Fatal(err)
	}
	list, _, err := backend.List(ctx, "INBOX", mail.Page{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	message, err := backend.Fetch(ctx, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	original, err := compose.ParseOriginal(ctx, list[0].ID, message.Raw)
	if err != nil {
		t.Fatal(err)
	}
	return original, backend
}

func draftFile(t *testing.T, d compose.Draft) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "draft.txt")
	if err := os.WriteFile(path, []byte(d.Text()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// sent is the messages in the Sent folder that hold text.
func sent(t *testing.T, backend *imap.Backend, text string) (found []mail.Message) {
	t.Helper()
	ctx := context.Background()
	list, _, err := backend.List(ctx, "Sent", mail.Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, summary := range list {
		message, err := backend.Fetch(ctx, summary.ID)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(message.Raw, []byte(text)) {
			found = append(found, message)
		}
	}
	return found
}

var dev = mail.Address{Name: "Dev", Email: "dev@example.org"}

func TestSendAReply(t *testing.T) {
	_, sink, path := devConfig(t, nil)
	original, backend := deliveredTo(t, path)
	d := compose.ReplyAll(original, dev, []string{dev.Email})
	d.Bcc = []mail.Address{{Email: "hidden@example.org"}}
	d.Body = "Yes, at noon." + d.Body
	args := []string{"send", "--config", path, "--account", "dev", "--draft", draftFile(t, d)}
	everyone := []string{"ada@example.org", "bob@example.org", "carol@example.org", "hidden@example.org"}

	out, _, err := rexmailctl(append(args, "--dry-run")...)
	if err != nil || !strings.Contains(out, "In-Reply-To: <two@example.org>") || !strings.Contains(out, "Recipients (4):") {
		t.Errorf("dry run: %v\n%s", err, out)
	}
	out, _, err = rexmailctl(args...)
	if err == nil || !strings.Contains(err.Error(), "--yes") || !strings.Contains(out, "hidden@example.org") {
		t.Errorf("without --yes: %v\n%s", err, out)
	}
	if n := len(sink.Messages()); n != 0 || sink.Logins() != 0 || len(sent(t, backend, "Yes, at noon.")) != 0 {
		t.Fatalf("something was sent before --yes: %d", n)
	}

	out, _, err = rexmailctl(append(args, "--yes")...)
	if err != nil || !strings.Contains(out, `A copy is in "Sent".`) {
		t.Fatalf("%v\n%s", err, out)
	}
	got := sink.Messages()
	if len(got) != 1 || got[0].From != dev.Email || !slices.Equal(got[0].To, everyone) {
		t.Fatalf("received %+q", got)
	}
	wire, err := netmail.ReadMessage(bytes.NewReader(got[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"To":          `"Ada" <ada@example.org>, "Bob" <bob@example.org>`,
		"Cc":          "<carol@example.org>",
		"Bcc":         "",
		"Subject":     "Re: Engines",
		"In-Reply-To": "<two@example.org>",
		"References":  "<one@example.org> <two@example.org>",
	} {
		if got := wire.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	parsed, err := render.Parse(got[0].Data)
	if err != nil || !strings.Contains(parsed.Plain, "Yes, at noon.") || !strings.Contains(parsed.Plain, "> Shall we meet?") {
		t.Errorf("body %q, %v", parsed.Plain, err)
	}
	if bytes.Contains(got[0].Data, []byte("hidden@")) {
		t.Errorf("Bcc is in the message:\n%s", got[0].Data)
	}
	copies := sent(t, backend, "Yes, at noon.")
	if len(copies) != 1 || !copies[0].Flags.Has(mail.Seen) || string(copies[0].Raw) != string(got[0].Data) {
		t.Errorf("copies: %+v", copies)
	}
}

func TestSendAForwardWithItsAttachments(t *testing.T) {
	_, sink, path := devConfig(t, nil)
	original, _ := deliveredTo(t, path)
	d := compose.Forward(original, dev)
	d.OriginalAccount = "dev"
	d.To = []mail.Address{{Email: "eve@example.org"}}
	note := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(note, []byte("a note"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.Attachments = append(d.Attachments, compose.Attachment{Path: note})
	if _, _, err := rexmailctl("send", "--config", path, "--account", "dev", "--draft", draftFile(t, d), "--yes"); err != nil {
		t.Fatal(err)
	}
	parsed, err := render.Parse(sink.Messages()[0].Data)
	if err != nil || len(parsed.Attachments) != 2 {
		t.Fatalf("%+v, %v", parsed.Attachments, err)
	}
	if parsed.Attachments[0].Name != "plan.pdf" || string(parsed.AttachmentData(0)) != "%PDF made up" ||
		parsed.Attachments[1].Name != "note.txt" || string(parsed.AttachmentData(1)) != "a note" {
		t.Errorf("attachments %+v", parsed.Attachments)
	}
}

// A folder of another message under the same numbers must not be attached.
func TestSendRefusesAPartOfADifferentMessage(t *testing.T) {
	_, sink, path := devConfig(t, nil)
	original, mailbox := deliveredTo(t, path)
	defer mailbox.Close()
	d := compose.Forward(original, dev)
	d.OriginalAccount, d.OriginalMessageID = "dev", "<someone-else@example.org>"
	d.To = []mail.Address{{Email: "eve@example.org"}}
	_, _, err := rexmailctl("send", "--config", path, "--account", "dev", "--draft", draftFile(t, d), "--yes")
	if err == nil || !strings.Contains(err.Error(), "not the one the draft was made from") || len(sink.Messages()) != 0 {
		t.Errorf("%v, %d messages", err, len(sink.Messages()))
	}
}

func TestSendThatCannotFileSaysItWasSent(t *testing.T) {
	server, sink, path := devConfig(t, nil)
	if err := server.User.Delete("Sent"); err != nil {
		t.Fatal(err)
	}
	d := compose.New(dev)
	d.To = []mail.Address{{Email: "a@example.org"}}
	_, _, err := rexmailctl("send", "--config", path, "--account", "dev", "--draft", draftFile(t, d), "--yes")
	if err == nil || !strings.Contains(err.Error(), "was sent, but no copy was saved") || len(sink.Messages()) != 1 {
		t.Errorf("%v, %d messages", err, len(sink.Messages()))
	}
}

func TestSendRefusesABadDraft(t *testing.T) {
	_, sink, path := devConfig(t, nil)
	draft := filepath.Join(t.TempDir(), "draft.txt")
	for text, want := range map[string]string{
		"From: dev@example.org\nTo: nobody\n\n":                                                            "line 2",
		"From: dev@example.org\nSubject: x\n\n":                                                            "no recipient",
		"From: dev@example.org\nTo: a@b.c\nAttach: /dev/zero\n\n":                                          "not a file",
		"From: dev@example.org\nTo: a@b.c\nOriginal: 1.1 INBOX\nOriginal-Account: dev\nAttach-Part: 1\n\n": "original message",
		// A part of a message is taken only from the account that holds it.
		"From: dev@example.org\nTo: a@b.c\nOriginal: 1.1 INBOX\nAttach-Part: 1\n\n":                         "another account",
		"From: dev@example.org\nTo: a@b.c\nOriginal: 1.1 INBOX\nOriginal-Account: work\nAttach-Part: 1\n\n": "another account",
	} {
		if err := os.WriteFile(draft, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, err := rexmailctl("send", "--config", path, "--account", "dev", "--draft", draft, "--yes")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", text, err)
		}
	}
	if len(sink.Messages()) != 0 {
		t.Error("sent")
	}
}

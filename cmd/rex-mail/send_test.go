package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	gosmtp "github.com/emersion/go-smtp"

	"rex-mail/internal/devimap"
	"rex-mail/internal/devsmtp"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
	"rex-mail/internal/ui"
)

const now = "undo_seconds = 0\neditor = "

// reviewed opens the review pane of a reply to the newest message.
func (w *writing) reviewed(t *testing.T) *writing {
	t.Helper()
	w.press("r")
	w.await(t, "Review · dev", "y send")
	return w
}

// inFolder is the flags and the text of the messages of a folder of a server.
func inFolder(t *testing.T, server *devimap.Server, folder string) (flags []mail.Flags, texts []string) {
	t.Helper()
	_, path := server.Addr(), filepath.Join(t.TempDir(), "config.toml")
	if err := server.WriteConfig(path); err != nil {
		t.Fatal(err)
	}
	accounts := loadAccounts(t, path)
	backend := imap.New(accounts[0], nil)
	defer backend.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, _, err := backend.List(ctx, folder, mail.Page{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, summary := range list {
		message, err := backend.Fetch(ctx, summary.ID)
		if err != nil {
			t.Fatal(err)
		}
		flags, texts = append(flags, message.Flags), append(texts, string(message.Raw))
	}
	return flags, texts
}

// answered reports whether the message with a subject has the answered flag.
func answered(t *testing.T, server *devimap.Server, subject string) bool {
	t.Helper()
	flags, texts := inFolder(t, server, "INBOX")
	for i, text := range texts {
		if strings.Contains(text, "Subject: "+subject+"\r\n") {
			return flags[i].Has(mail.Answered)
		}
	}
	t.Fatalf("no message %q", subject)
	return false
}

func (w *writing) delivered(t *testing.T) devsmtp.Message {
	t.Helper()
	w.await(t, "Sent to ")
	sent := w.smtp.Messages()
	if len(sent) != 1 {
		t.Fatalf("%d messages", len(sent))
	}
	return sent[0]
}

func TestSendsAReplyFilesItAndFlagsTheOriginal(t *testing.T) {
	w := writer(t, now+appends("On it."), devsmtp.Options{}).start(t).reviewed(t)
	w.press("y")
	message := w.delivered(t)
	if !slices.Equal(message.To, []string{"ci@example.org"}) || !strings.Contains(string(message.Data), "In-Reply-To: <") ||
		!strings.Contains(string(message.Data), "On it.") {
		t.Errorf("to %v:\n%s", message.To, message.Data)
	}
	_, sent := inFolder(t, w.imap, "Sent")
	if !slices.Contains(sent, string(message.Data)) {
		t.Errorf("sent folder: %q", sent)
	}
	if !answered(t, w.imap, "Build failed on main") {
		t.Error("the original is not flagged as answered")
	}
	if len(w.drafts()) != 0 || len(w.files(t)) != 0 {
		t.Errorf("drafts %v, files %v", w.drafts(), w.files(t))
	}
}

func TestUndoWithinTheWindowSendsNothing(t *testing.T) {
	w := writer(t, "undo_seconds = 2\neditor = "+appends("x"), devsmtp.Options{}).start(t).reviewed(t)
	w.press("y")
	w.await(t, "Sending in ", "z takes it back")
	w.press("z")
	w.await(t, "Review · dev", "Not sent.")
	time.Sleep(2500 * time.Millisecond)
	w.one(t, ui.OutgoingReview)
	if n := len(w.smtp.Messages()); n != 0 {
		t.Errorf("%d messages were sent", n)
	}
}

// A draft is of the account it was started on, whatever the block shows by the
// time it is sent.
func TestSwitchingAccountDoesNotMoveADraft(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	w := writer(t, now+`["/bin/sh", "-c", "while [ ! -e '`+gate+`' ]; do sleep 0.05; done; echo mine >>\"$0\""]`, devsmtp.Options{}).start(t)
	// The second account sends as someone else.
	data, err := os.ReadFile(w.config)
	if err != nil {
		t.Fatal(err)
	}
	other := strings.Replace(string(data), `name = "second"`, "name = \"second\"\nfrom = \"second@example.org\"", 1)
	if err := os.WriteFile(w.config, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	w.press("\x12")
	w.await(t, "Build failed on main", "live")
	w.press("r")
	w.one(t, ui.OutgoingEditing)
	w.press("]")
	w.await(t, "second", "Build failed on main")
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.await(t, "Review · dev")
	w.press("y")
	if message := w.delivered(t); message.From != "dev@example.org" {
		t.Errorf("sent from %s", message.From)
	}
	_, mine := inFolder(t, w.imap, "Sent")
	_, theirs := inFolder(t, w.imap2, "Sent")
	// Each folder is seeded with one message.
	if len(mine) != 2 || len(theirs) != 1 || answered(t, w.imap2, "Build failed on main") || !answered(t, w.imap, "Build failed on main") {
		t.Errorf("%d copies in the account's folder, %d in the other's", len(mine), len(theirs))
	}
}

// The command of a reply asked for before a switch must not start it on the
// other account.
func TestAReplyDoesNotStartOnAnotherAccount(t *testing.T) {
	w := writer(t, now+appends("x"), devsmtp.Options{}).start(t)
	w.press("r]")
	w.await(t, "second", "Build failed on main")
	// Until its editor is done it writes files next to the draft.
	if draft := w.one(t, ui.OutgoingReview); draft.Account != "dev" {
		t.Errorf("a draft of %q", draft.Account)
	}
}

func TestDoesNotSendForAnAccountThatWasChanged(t *testing.T) {
	w := writer(t, now+appends("x"), devsmtp.Options{}).start(t).reviewed(t)
	data, err := os.ReadFile(w.config)
	if err != nil {
		t.Fatal(err)
	}
	// "dev" now signs in somewhere else.
	_, port, _ := strings.Cut(w.imap2.Addr(), ":")
	old := strconv.Itoa(w.imapGate.port)
	changed := strings.Replace(string(data), "port = "+old+",", "port = "+port+",", 1)
	if err := os.WriteFile(w.config, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	w.press("y")
	w.await(t, "Not sent.", "no longer set up as it was")
	if n := len(w.smtp.Messages()); n != 0 {
		t.Errorf("%d messages were sent", n)
	}
}

func TestSaysWhyAMessageDidNotGo(t *testing.T) {
	for name, c := range map[string]struct {
		options devsmtp.Options
		say     string
	}{
		"a refused recipient": {devsmtp.Options{Reject: []string{"ci@example.org"}}, "ci@example.org"},
		"a wrong password":    {devsmtp.Options{Username: devimap.Username, Password: "another"}, "Sign-in failed"},
		"too large":           {devsmtp.Options{MaxBytes: 10}, "too large"},
		"refused content": {devsmtp.Options{Received: func(devsmtp.Message) error {
			return &gosmtp.SMTPError{Code: 554, EnhancedCode: gosmtp.EnhancedCode{5, 7, 1}, Message: "no"}
		}}, "554"},
	} {
		t.Run(name, func(t *testing.T) {
			w := writer(t, now+appends("x"), c.options).start(t).reviewed(t)
			w.press("y")
			w.await(t, "Not sent.", "Review · dev", c.say)
			w.one(t, ui.OutgoingReview)
			time.Sleep(300 * time.Millisecond)
			if n := w.smtp.Logins(); n > 1 {
				t.Errorf("tried %s times", strconv.Itoa(n))
			}
		})
	}
}

// A server that always says "later" is asked again, but not for ever.
func TestGivesUpOnAServerThatKeepsPuttingItOff(t *testing.T) {
	w := writer(t, now+appends("x"), devsmtp.Options{Received: func(devsmtp.Message) error {
		return &gosmtp.SMTPError{Code: 451, EnhancedCode: gosmtp.EnhancedCode{4, 7, 1}, Message: "Greylisted\x1b[31m, come back"}
	}}).start(t).reviewed(t)
	w.shared.outbox.mu.Lock()
	w.shared.outbox.giveUp = 500 * time.Millisecond
	w.shared.outbox.mu.Unlock()
	w.press("y")
	w.await(t, "The server does not take it yet", "451 4.7.1 Greylisted [31m, come back")
	w.await(t, "Review · dev", "The server has refused it since", "451 4.7.1 Greylisted [31m, come back")
	w.one(t, ui.OutgoingReview)
	tried := w.smtp.Logins()
	time.Sleep(time.Second)
	if tried < 2 || w.smtp.Logins() != tried {
		t.Errorf("tried %d times, and then %d", tried, w.smtp.Logins())
	}
}

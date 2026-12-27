package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/devsmtp"
	"rex-mail/internal/ui"
)

// overwrite changes the text of the only draft, as an editor that went on in
// the background does.
func (w *writing) overwrite(t *testing.T, old, new string) {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(w.state, "drafts", "*", "draft.txt"))
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	text, err := os.ReadFile(found[0])
	if err != nil || !strings.Contains(string(text), old) {
		t.Fatalf("%v: no %q in\n%s", err, old, text)
	}
	if err := os.WriteFile(found[0], []byte(strings.Replace(string(text), old, new, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestADraftThatChangesUnderReviewIsNotSent(t *testing.T) {
	w := writer(t, now+appends("Yes."), devsmtp.Options{}).start(t).reviewed(t)
	w.overwrite(t, "Yes.", "No.")
	w.press("y") // before anything can have told the pane
	w.await(t, "Not sent.", "changed on disk")
	w.one(t, ui.OutgoingReview)

	w.press("j")
	w.await(t, "! Changed on disk after you read it", "r read it again")
	w.press("y")
	w.await(t, "It changed on disk after you read it. Press r")
	w.press("a/etc/hosts\r") // which would write the text anew
	w.await(t, "changed on disk")
	if n := len(w.smtp.Messages()); n != 0 {
		t.Fatalf("%d sent", n)
	}

	w.press("r")
	w.await(t, "No.", "y send")
	w.press("y")
	if data := string(w.delivered(t).Data); !strings.Contains(data, "\r\nNo.\r\n") {
		t.Errorf("sent:\n%s", data)
	}
}

func TestTheReviewPaneSaysThatItsDraftChanged(t *testing.T) {
	w := writer(t, now+appends("Yes."), devsmtp.Options{}).start(t).reviewed(t)
	w.overwrite(t, "Yes.", "No.")
	w.await(t, "! Changed on disk after you read it")
}

func TestWhatWasConfirmedIsWhatIsSent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "offer.txt")
	if err := os.WriteFile(file, []byte("one hundred"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := writer(t, "undo_seconds = 2\neditor = "+appends("Yes."), devsmtp.Options{}).start(t).reviewed(t)
	w.press("a" + file + "\r")
	w.await(t, "📎 offer.txt  11 B")
	w.press("y")
	w.await(t, "Sending in ")
	w.overwrite(t, "Yes.", "No.")
	w.overwrite(t, "ci@example.org", "leak@evil.example")
	if err := os.WriteFile(file, []byte("nine hundred"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.press("O\r")
	w.await(t, "In the outbox: queued", "ci@example.org", "Yes.", "📎 offer.txt  11 B")
	w.press("q")
	message := w.delivered(t)
	data := string(message.Data)
	if !slices.Equal(message.To, []string{"ci@example.org"}) || !strings.Contains(data, "\r\nYes.\r\n") ||
		!strings.Contains(data, "b25lIGh1bmRyZWQ=") { // one hundred
		t.Errorf("to %v:\n%s", message.To, data)
	}
}

func TestTakingASendBackDropsTheMessageThatWasBuilt(t *testing.T) {
	w := writer(t, "undo_seconds = 30\neditor = "+appends("x"), devsmtp.Options{}).start(t).reviewed(t)
	built := func() []string {
		found, _ := filepath.Glob(filepath.Join(w.state, "drafts", "*", "*.eml"))
		return found
	}
	for _, key := range []string{"z", "O\re"} {
		w.press("y")
		w.await(t, "Sending in ")
		if len(built()) != 1 {
			t.Fatalf("kept %v", built())
		}
		w.press(key)
		w.until(t, "dropped the message", func() bool { return len(built()) == 0 })
		w.await(t, "Review · dev")
		w.one(t, ui.OutgoingReview)
	}
}

// A message whose bytes are not the ones that were confirmed does not go.
func TestAMessageThatWasTamperedWithIsNotSent(t *testing.T) {
	w := writer(t, "undo_seconds = 1\neditor = "+appends("x"), devsmtp.Options{}).start(t).reviewed(t)
	w.press("y")
	w.await(t, "Sending in ")
	found, _ := filepath.Glob(filepath.Join(w.state, "drafts", "*", "message.eml"))
	if len(found) != 1 {
		t.Fatal(found)
	}
	if err := os.WriteFile(found[0], []byte("Subject: other\r\n\r\nother\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.await(t, "Review · dev", "not the one that was confirmed")
	time.Sleep(300 * time.Millisecond)
	if n := len(w.smtp.Messages()); n != 0 {
		t.Errorf("%d sent", n)
	}
}

package main

import (
	"strings"
	"testing"

	"rex-mail/internal/mail"

	"rex-mail/internal/devsmtp"
)

// openDrafts shows the drafts folder of the account.
func (w *writing) openDrafts(t *testing.T) {
	t.Helper()
	for range 20 {
		if strings.Contains(w.screen(), "│ Drafts") || strings.Contains(w.screen(), " Drafts · ") {
			break
		}
		w.press("hjl")
		w.settle(t)
	}
}

func TestSavesADraftContinuesItAndReplacesTheCopy(t *testing.T) {
	w := writer(t, now+appends("First thoughts."), devsmtp.Options{}).start(t).reviewed(t)
	w.press("s")
	w.await(t, "Saved to the drafts folder.")
	flags, saved := inFolder(t, w.imap, "Drafts")
	if len(saved) != 1 || !flags[0].Has(mail.Draft) || !strings.Contains(saved[0], "First thoughts.") ||
		len(w.files(t)) != 0 || len(w.smtp.Messages()) != 0 {
		t.Fatalf("drafts %q, flags %v, files %v", saved, flags, w.files(t))
	}

	w.press("\x12")
	w.openDrafts(t)
	w.await(t, "Re: Build failed on main")
	w.press("c")
	w.await(t, "Review · dev", "To:      CI <ci@example.org>", "First thoughts.")
	w.press("s")
	w.await(t, "Saved to the drafts folder.")
	_, again := inFolder(t, w.imap, "Drafts")
	if len(again) != 1 || again[0] == saved[0] {
		t.Fatalf("drafts %q", again)
	}

	w.press("\x12")
	w.settle(t)
	w.await(t, "Re: Build failed on main")
	w.press("c")
	w.await(t, "Review · dev", "First thoughts.")
	w.press("y")
	message := w.delivered(t)
	if !strings.Contains(string(message.Data), "First thoughts.") || !strings.Contains(string(message.Data), "In-Reply-To: <") {
		t.Errorf("sent:\n%s", message.Data)
	}
	w.until(t, "removed the draft", func() bool { return len(w.files(t)) == 0 })
	if _, left := inFolder(t, w.imap, "Drafts"); len(left) != 0 {
		t.Errorf("the copy stays: %q", left)
	}
}

func TestADraftThatCannotBeSavedIsKept(t *testing.T) {
	w := writer(t, now+appends("x"), devsmtp.Options{}).start(t).reviewed(t)
	w.imapGate.shut(true)
	w.press("s")
	w.await(t, "Not saved")
	if len(w.drafts()) != 1 {
		t.Errorf("drafts %+v", w.drafts())
	}
}

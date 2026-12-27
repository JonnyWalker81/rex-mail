package main

import (
	"os"
	"path/filepath"
	"testing"

	"rex-mail/internal/devsmtp"
	"rex-mail/internal/rexplugin"
	"rex-mail/internal/ui"
)

// popped is a block of only the message with a subject.
func (w *writing) popped(t *testing.T, id, subject string) testApp {
	t.Helper()
	a := w.block(id, `{"message":`+identity(subjectOf(t, listed(t, w.config), "dev", subject))+`,"view":"reader","only":true}`)
	a.Resize(rexplugin.Size{Columns: 80, Rows: 24})
	a.await(t, "Subject: "+subject, "q close")
	return a
}

// gated is an editor that is done once a file is there.
func gated(t *testing.T) (editor string, open func()) {
	t.Helper()
	gate := filepath.Join(t.TempDir(), "gate")
	return `["/bin/sh", "-c", "while [ ! -e '` + gate + `' ]; do sleep 0.05; done; echo mine >>\"$0\""]`, func() {
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnAnswerFromABlockOfOneMessageShowsInTheOthers(t *testing.T) {
	const subject = "Build failed on main"
	w := writer(t, now+appends("On it."), devsmtp.Options{}).start(t)
	inSent := w.block("block:sent", "")
	inSent.await(t, subject)
	inSent.choose(4)
	inSent.await(t, "› Sent", "live")
	pop := w.popped(t, "block:pop", subject)

	pop.press("r")
	pop.await(t, "Review · dev", "To (1)   ci@example.org", "On it.", "y send")
	pop.press("y")
	pop.await(t, "Sent to ci@example.org.")
	pop.press("j")
	pop.await(t, "↩ answered")
	w.await(t, "↩ "+subject)
	inSent.await(t, "Re: "+subject)
	if n := len(w.smtp.Messages()); n != 1 {
		t.Errorf("%d messages were sent", n)
	}
}

func TestAQuickReplyFromABlockOfOneMessageIsReviewedThere(t *testing.T) {
	w := writer(t, now+appends("x"), devsmtp.Options{}).start(t)
	pop := w.popped(t, "block:pop", "Build failed on main")
	if err := pop.quickReply(pop.quick(t), "On it."); err != nil {
		t.Fatal(err)
	}
	pop.await(t, "Review · dev", "On it.", "y send")
	pop.press("q")
	pop.await(t, "The draft is kept. O in a full mail block lists it. q closes.")
}

func TestTheDraftOfAClosedBlockComesUpInAFullOne(t *testing.T) {
	editor, done := gated(t)
	w := writer(t, now+editor, devsmtp.Options{}).start(t)
	other := w.popped(t, "block:other", "Lunch on Friday? 🍜")
	pop := w.popped(t, "block:pop", "Build failed on main")
	pop.press("r")
	pop.one(t, ui.OutgoingEditing)
	pop.press("q")
	pop.await(t, "The draft is still in its editor.")
	pop.Close()
	w.Close()
	done()
	// A block of another message is no place for it.
	other.one(t, ui.OutgoingReview)
	other.await(t, "Lunch on Friday?", "q close")

	full := w.block("block:full", "")
	full.await(t, "Review · dev", "Re: Build failed on main", "mine")
	full.press("y")
	w.testApp = full
	w.delivered(t)
}

func TestADraftUnderReviewInAClosedBlockComesUpInTheNextFullOne(t *testing.T) {
	w := writer(t, now+appends("x"), devsmtp.Options{}).start(t)
	pop := w.popped(t, "block:pop", "Build failed on main")
	w.Close()
	pop.press("r")
	pop.await(t, "Review · dev")
	pop.Close()
	w.block("block:full", "").await(t, "Review · dev", "Re: Build failed on main")
}

func TestASendGoesOutAfterItsBlockWasClosedByTriage(t *testing.T) {
	record := fakeRex(t)
	w := writer(t, "undo_seconds = 1\neditor = "+appends("x"), devsmtp.Options{}).start(t)
	pop := w.popped(t, "block:pop", "Build failed on main")
	pop.press("r")
	pop.await(t, "Review · dev")
	pop.press("y")
	pop.await(t, "Sending in ")
	pop.press("e")
	pop.said(t, record, `{"block":"block:pop"}`)
	pop.Close()
	w.delivered(t)
}

func TestASendIsTakenBackInTheBlockThatAskedForIt(t *testing.T) {
	w := writer(t, "undo_seconds = 30\neditor = "+appends("x"), devsmtp.Options{}).start(t)
	pop := w.popped(t, "block:pop", "Build failed on main")
	pop.press("r")
	pop.await(t, "Review · dev")
	pop.press("y")
	w.await(t, "Sending in ")
	w.press("z")
	w.await(t, "Review · dev", "Not sent. The draft is kept.")
	pop.await(t, "q close")
}

package main

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"rex-mail/internal/devsmtp"
	"rex-mail/internal/ui"
)

// gate passes connections on to a server while it is open.
type gate struct {
	port int

	mu     sync.Mutex
	closed bool
	open   []net.Conn
}

func newGate(t *testing.T, target string) *gate {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	g := &gate{port: listener.Addr().(*net.TCPAddr).Port}
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			g.mu.Lock()
			closed := g.closed
			g.mu.Unlock()
			to, err := net.Dial("tcp", target)
			if closed || err != nil {
				from.Close()
				continue
			}
			g.mu.Lock()
			g.open = append(g.open, from, to)
			g.mu.Unlock()
			go func() { io.Copy(to, from); to.Close() }()
			go func() { io.Copy(from, to); from.Close() }()
		}
	}()
	return g
}

// shut closes the gate, and the connections through it.
func (g *gate) shut(closed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = closed
	if closed {
		for _, c := range g.open {
			c.Close()
		}
		g.open = nil
	}
}

// offline sends a reply while the SMTP server cannot be reached.
func offline(t *testing.T) *writing {
	t.Helper()
	w := writer(t, now+appends("Later."), devsmtp.Options{}).start(t).reviewed(t)
	w.smtpGate.shut(true)
	w.press("y")
	w.await(t, "Cannot reach the server", "Outbox 1")
	return w
}

func (w *writing) sentOnce(t *testing.T) {
	t.Helper()
	w.until(t, "emptied the outbox", func() bool { return len(w.drafts()) == 0 })
	time.Sleep(500 * time.Millisecond)
	if n := len(w.smtp.Messages()); n != 1 {
		t.Errorf("%d messages were sent", n)
	}
}

func TestKeepsAnUnsentMessageAndSendsItOnce(t *testing.T) {
	w := offline(t)
	for _, file := range w.files(t) {
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", file, info.Mode(), err)
		}
	}
	// It is tried more than once while the server is away.
	time.Sleep(500 * time.Millisecond)
	w.one(t, ui.OutgoingQueued)
	w.smtpGate.shut(false)
	w.sentOnce(t)
}

func TestTheOutboxSurvivesARestart(t *testing.T) {
	w := offline(t)
	// Stopping in the middle of an attempt would bring the message back for
	// review.
	w.until(t, "stopped between two attempts", func() bool {
		outbox := &w.shared.outbox
		outbox.mu.Lock()
		defer outbox.mu.Unlock()
		outbox.closed = outbox.drafts[0].State == stateQueued
		return outbox.closed
	})
	w.restart(t)
	w.await(t, "Outbox 1")
	w.smtpGate.shut(false)
	w.sentOnce(t)
}

// Nobody can take back a send that a restart makes at once.
func TestASendCutShortInItsUndoWindowComesBackForReview(t *testing.T) {
	w := writer(t, "undo_seconds = 1\neditor = "+appends("x"), devsmtp.Options{}).start(t).reviewed(t)
	w.press("y")
	w.await(t, "Sending in ")
	w.Close()
	w.shared.outbox.close()
	time.Sleep(1200 * time.Millisecond) // the window ends meanwhile
	w.start(t)
	w.await(t, "Review · dev", "stopped before this was sent")
	time.Sleep(500 * time.Millisecond)
	w.one(t, ui.OutgoingReview)
	if n := len(w.smtp.Messages()); n != 0 {
		t.Fatalf("%d messages were sent", n)
	}
	w.press("y")
	w.delivered(t)
}

var folderCounted = regexp.MustCompile(`Projects/rex +1 `)

func TestOpensDiscardsAndSendsFromTheOutbox(t *testing.T) {
	w := offline(t)
	outbox := &w.shared.outbox
	attempts := func() int {
		r, _ := outbox.snapshot(w.drafts()[0].ID)
		return r.Attempts
	}
	// Each answer of the account has it tried again, and the last one of the
	// start is the count of the folders.
	w.until(t, "counted the folders", func() bool { return folderCounted.MatchString(w.screen()) })
	outbox.mu.Lock()
	outbox.retry, outbox.longest = time.Hour, time.Hour
	outbox.mu.Unlock()
	w.until(t, "backed off", func() bool {
		r, _ := outbox.snapshot(w.drafts()[0].ID)
		return r.State == stateQueued && time.Until(r.NotBefore) > time.Minute
	})
	// Loading again has it tried once more, and then not for an hour.
	before := attempts()
	w.press("\x12")
	w.until(t, "tried again", func() bool { return attempts() > before && w.drafts()[0].State == ui.OutgoingQueued })
	w.press("O")
	w.await(t, "Re: Build failed on main", "queued")
	w.press("\r")
	w.await(t, "Review · dev", "In the outbox: queued", "y send now")
	w.press("d")
	w.await(t, "Press d again")
	w.press("d")
	w.until(t, "discarded", func() bool { return len(w.drafts()) == 0 })
	w.smtpGate.shut(false)
	time.Sleep(500 * time.Millisecond)
	if n := len(w.smtp.Messages()); n != 0 || len(w.files(t)) != 0 {
		t.Errorf("%d messages, files %v", n, w.files(t))
	}
}

// The process can die after the server took the message and before that was
// recorded. The record still says sending, and that is never sent again.
func TestACrashDuringSendingDoesNotSendAgain(t *testing.T) {
	copied := t.TempDir()
	var w *writing
	w = writer(t, now+appends("x"), devsmtp.Options{Received: func(devsmtp.Message) error {
		// The disk as it is when the server takes the message.
		return os.CopyFS(filepath.Join(copied, "drafts"), os.DirFS(filepath.Join(w.state, "drafts")))
	}}).start(t).reviewed(t)
	w.press("y")
	w.delivered(t)

	w.state = copied
	w.restart(t)
	w.await(t, "Review · dev", "stopped while sending this", "may send it twice")
	draft := w.one(t, ui.OutgoingReview)
	time.Sleep(500 * time.Millisecond)
	if n := len(w.smtp.Messages()); n != 1 || draft.Problem == "" {
		t.Errorf("%d messages, %+v", n, draft)
	}
}

// And once it is recorded, only the copy and the flag are left to do.
func TestACrashAfterSendingFilesTheCopyAndDoesNotSendAgain(t *testing.T) {
	var w *writing
	w = writer(t, now+appends("x"), devsmtp.Options{Received: func(devsmtp.Message) error {
		w.imapGate.shut(true)
		return nil
	}}).start(t).reviewed(t)
	w.press("y")
	w.await(t, "The copy waits for the mail server.")
	w.one(t, ui.OutgoingSent)
	w.imapGate.shut(false)
	w.restart(t)
	w.sentOnce(t)
	_, sent := inFolder(t, w.imap, "Sent")
	if !slices.Contains(sent, string(w.smtp.Messages()[0].Data)) || !answered(t, w.imap, "Build failed on main") {
		t.Errorf("sent folder %q", sent)
	}
}

// second is another plugin process with the same state directory.
func (w *writing) second(t *testing.T) *writing {
	t.Helper()
	other := *w
	return other.start(t)
}

func TestASecondPluginSendsNothingUntilTheFirstEnds(t *testing.T) {
	w := writer(t, "undo_seconds = 2\neditor = "+appends("x"), devsmtp.Options{}).start(t).reviewed(t)
	w.press("y")
	w.await(t, "Sending in ")
	other := w.second(t)
	other.await(t, "Outbox 1")
	other.press("O")
	other.await(t, "Outbox: Another rex-mail holds the outbox")
	other.press("\r")
	other.await(t, "Review · dev", "Another rex-mail holds the outbox", "j/k scroll  esc close")
	other.press("ysedd")
	other.press("qz")
	other.await(t, "There is no send to take back.")
	other.press("c")
	other.await(t, "Could not start the draft. Another rex-mail holds the outbox")

	w.delivered(t)
	time.Sleep(time.Second)
	if n := len(w.smtp.Messages()); n != 1 {
		t.Fatalf("%d messages were sent", n)
	}
	other.until(t, "saw it go", func() bool { return len(other.drafts()) == 0 })

	// What the first one leaves behind, the second one goes on with.
	w.reviewed(t)
	w.Close()
	w.shared.outbox.close()
	other.await(t, "Review · dev", "ci@example.org")
	other.one(t, ui.OutgoingReview)
	other.press("y")
	other.until(t, "sent it", func() bool { return len(w.smtp.Messages()) == 2 })
}

func TestOneOfManyClaimsAMessage(t *testing.T) {
	store := draftStore(t.TempDir())
	r := &draftRecord{}
	if err := store.create(r, "text"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writeMessage(r.ID, []byte("message")); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error)
	for range 20 {
		go func() { errs <- store.claim(r.ID) }()
	}
	claimed := 0
	for range 20 {
		if err := <-errs; err == nil {
			claimed++
		} else if !errors.Is(err, errClaimed) {
			t.Error(err)
		}
	}
	if claimed != 1 {
		t.Errorf("%d claimed it", claimed)
	}
}

// An editor that never ends, or whose end is missed, must not take the draft
// with it until a restart.
func TestADraftInItsEditorIsListedAndCanBeTakenBack(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	w := writer(t, now+`["/bin/sh", "-c", "echo first >>\"$0\"; while [ ! -e '`+gate+`' ]; do sleep 0.05; done; echo second >>\"$0\""]`, devsmtp.Options{}).start(t)
	w.press("r")
	w.one(t, ui.OutgoingEditing)
	w.press("O")
	w.await(t, "Outbox 1", "Re: Build failed on main", "editing")
	time.Sleep(200 * time.Millisecond)
	w.press("\r")
	w.await(t, "In the outbox: editing", "r take it back from its editor")
	w.press("yr")
	w.one(t, ui.OutgoingReview)
	w.await(t, "first", "y send")

	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.await(t, "! Changed on disk after you read it")
	w.one(t, ui.OutgoingReview)
	if n := len(w.smtp.Messages()); n != 0 {
		t.Errorf("%d messages were sent", n)
	}
}

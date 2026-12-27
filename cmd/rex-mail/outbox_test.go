package main

import (
	"io"
	"net"
	"os"
	"path/filepath"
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
	w.restart(t)
	w.await(t, "Outbox 1")
	w.smtpGate.shut(false)
	w.sentOnce(t)
}

func TestOpensDiscardsAndSendsFromTheOutbox(t *testing.T) {
	w := offline(t)
	w.shared.outbox.retry = time.Hour
	w.until(t, "backed off", func() bool { return w.drafts()[0].State == ui.OutgoingQueued })
	w.press("\x12")
	w.await(t, "Build failed on main")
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

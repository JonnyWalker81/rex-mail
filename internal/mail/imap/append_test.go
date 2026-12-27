package imap_test

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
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

// slowly passes connections on to a server, at 64 KB every 10 ms.
func slowly(t *testing.T, server string) (addr string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			from.(*net.TCPConn).SetReadBuffer(64 << 10)
			to, err := net.Dial("tcp", server)
			if err != nil {
				from.Close()
				continue
			}
			go func() { io.Copy(from, to); from.Close() }()
			go func() {
				defer to.Close()
				for {
					n, err := io.CopyN(to, from, 64<<10)
					if n == 0 || err != nil {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
		}
	}()
	return listener.Addr().String()
}

// The server has nothing to say while it is sent a large message, and what the
// user asks for meanwhile does not wait.
func TestALargeMessageIsFiledOverASlowConnection(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.deliver(t, "INBOX", letter("one"))
	b := imap.New(account(t, slowly(t, s.addr)), nil)
	defer b.Close()
	b.SeparateCounts()
	const silence = 300 * time.Millisecond
	imap.Hurry(b, time.Minute, silence)
	list(t, b, "INBOX")

	raw := []byte("Subject: large\r\n\r\n" + strings.Repeat(strings.Repeat("x", 70)+"\r\n", 100_000))
	began, filed := time.Now(), make(chan error, 1)
	go func() { filed <- b.Append(testContext(t), "INBOX", raw, mail.Seen) }()
	time.Sleep(silence / 2)
	if list(t, b, "INBOX"); len(filed) > 0 {
		t.Error("the list waited for the message")
	}
	if err := <-filed; err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took < 2*silence {
		t.Errorf("filed in %s, too soon to prove anything", took)
	}
}

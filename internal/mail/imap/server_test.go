package imap_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"rex-mail/internal/config"
	"rex-mail/internal/mail/imap"
)

const (
	username = "me@example.org"
	password = "s3cret"
)

// server is an in-memory IMAP server on a loopback port.
type server struct {
	user *imapmemserver.User
	addr string

	mu    sync.Mutex
	conns []net.Conn
	open  int
	heard bytes.Buffer // everything the clients sent
}

type serverConfig struct {
	caps     []goimap.Cap // beyond IMAP4rev1
	startTLS *tls.Config  // offers STARTTLS
	tls      *tls.Config  // TLS from the first byte
	// wrap replaces behaviour of each new session.
	wrap func(imapserver.SessionIMAP4rev2) imapserver.Session
	// heard and said reword what the server receives and sends, to stand in
	// for what the in-memory server cannot do. heard must not lengthen.
	heard, said func(string) string
}

var allCaps = []goimap.Cap{goimap.CapUIDPlus, goimap.CapMove, goimap.CapSpecialUse, goimap.CapListExtended}

func startServer(t *testing.T, c serverConfig) *server {
	t.Helper()
	memory := imapmemserver.New()
	s := &server{user: imapmemserver.NewUser(username, password)}
	memory.AddUser(s.user)
	s.create(t, "INBOX")

	if c.caps == nil {
		c.caps = allCaps
	}
	caps := goimap.CapSet{goimap.CapIMAP4rev1: {}}
	for _, name := range c.caps {
		caps[name] = struct{}{}
	}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			var session imapserver.Session = conforming{memory.NewSession().(imapserver.SessionIMAP4rev2)}
			if c.wrap != nil {
				session = c.wrap(session.(imapserver.SessionIMAP4rev2))
			}
			return session, nil, nil
		},
		Caps:         caps,
		TLSConfig:    c.startTLS,
		InsecureAuth: c.startTLS == nil,
		Logger:       log.New(io.Discard, "", 0),
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.addr = listener.Addr().String()
	accept := listener
	if c.tls != nil {
		accept = tls.NewListener(accept, c.tls)
	}
	go srv.Serve(&recorder{accept, s, c})
	t.Cleanup(func() { srv.Close() })
	return s
}

// conforming fixes what the in-memory server gets wrong: when no message
// matches a COPY or MOVE it sends a COPYUID with empty sets, which the protocol
// does not allow and clients cannot parse.
type conforming struct{ imapserver.SessionIMAP4rev2 }

// Idle also reports what changed just before it began, which the in-memory
// server holds back until the next change.
func (c conforming) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	for {
		if err := c.Poll(w, true); err != nil {
			return err
		}
		select {
		case <-stop:
			return nil
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (c conforming) Copy(set goimap.NumSet, dest string) (*goimap.CopyData, error) {
	data, err := c.SessionIMAP4rev2.Copy(set, dest)
	if data != nil && len(data.SourceUIDs) == 0 {
		data = nil
	}
	return data, err
}

func (c conforming) Move(w *imapserver.MoveWriter, set goimap.NumSet, dest string) error {
	criteria := &goimap.SearchCriteria{UID: []goimap.UIDSet{append(goimap.UIDSet(nil), set.(goimap.UIDSet)...)}}
	found, err := c.Search(imapserver.NumKindUID, criteria, &goimap.SearchOptions{})
	if err != nil || found.Count == 0 {
		return err
	}
	return c.SessionIMAP4rev2.Move(w, set, dest)
}

type recorder struct {
	net.Listener
	s *server
	c serverConfig
}

func (r *recorder) Accept() (net.Conn, error) {
	conn, err := r.Listener.Accept()
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.conns = append(r.s.conns, conn)
	r.s.open++
	return &tapped{Conn: conn, r: r}, nil
}

type tapped struct {
	net.Conn
	r    *recorder
	gone sync.Once
}

func (c *tapped) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.r.s.mu.Lock()
	c.r.s.heard.Write(p[:n])
	c.r.s.mu.Unlock()
	if c.r.c.heard != nil {
		n = copy(p, c.r.c.heard(string(p[:n])))
	}
	return n, err
}

// Close is what the server does once it is done with a connection.
func (c *tapped) Close() error {
	c.gone.Do(func() {
		c.r.s.mu.Lock()
		defer c.r.s.mu.Unlock()
		c.r.s.open--
	})
	return c.Conn.Close()
}

func (c *tapped) Write(p []byte) (int, error) {
	out := p
	if c.r.c.said != nil {
		out = []byte(c.r.c.said(string(p)))
	}
	if _, err := c.Conn.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// received is what the clients have sent so far.
func (s *server) received() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.heard.String()
}

// live counts the connections the server is still serving.
func (s *server) live() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

// connections counts the connections made so far.
func (s *server) connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// hangUp closes every connection the server has, as an idle timeout would.
func (s *server) hangUp() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, conn := range s.conns {
		conn.Close()
	}
}

func (s *server) create(t *testing.T, folder string) {
	t.Helper()
	if err := s.user.Create(folder, nil); err != nil {
		t.Fatal(err)
	}
}

func (s *server) deliver(t *testing.T, folder, message string, flags ...goimap.Flag) {
	t.Helper()
	raw := []byte(strings.ReplaceAll(message, "\n", "\r\n"))
	_, err := s.user.Append(folder, bytes.NewReader(raw), &goimap.AppendOptions{
		Flags: flags,
		Time:  time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func letter(subject string) string {
	return fmt.Sprintf("From: Ann <ann@example.org>\nTo: me@example.org\nSubject: %s\nDate: Mon, 02 Mar 2026 09:30:00 +0000\n\nHello.\n", subject)
}

// account loads an account for the server the way a user's file would.
func account(t *testing.T, addr string, extra ...string) config.Account {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{
		"name":             `"test"`,
		"email":            fmt.Sprintf("%q", username),
		"imap.host":        fmt.Sprintf("%q", host),
		"imap.port":        port,
		"imap.security":    `"insecure"`,
		"password.command": fmt.Sprintf(`["echo", %q]`, password),
	}
	for _, line := range extra {
		key, value, _ := strings.Cut(line, " = ")
		settings[key] = value
	}
	file := "version = 1\n[[account]]\n"
	for key, value := range settings {
		file += key + " = " + value + "\n"
	}
	path := filepath.Join(t.TempDir(), "accounts.toml")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	accounts, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return accounts[0]
}

func connect(t *testing.T, s *server, extra ...string) *imap.Backend {
	t.Helper()
	b := imap.New(account(t, s.addr, extra...), nil)
	t.Cleanup(func() { b.Close() })
	return b
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// Package devimap is an in-memory IMAP server, for running and testing rex-mail
// without a provider.
package devimap

import (
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// The dev account, which the dev SMTP server takes too.
const (
	Username = "dev@example.org"
	Password = "dev-password"
)

// Folder is one that a server starts with.
type Folder struct {
	Name string
	// Use is its special use. The in-memory server cannot give a folder one, so
	// if any folder has one, LIST is answered with these folders and no others.
	Use imap.MailboxAttr
}

// Options says what a server holds and how it speaks.
type Options struct {
	Username, Password string // the dev account's when empty
	Folders            []Folder
	Caps               []imap.Cap  // beyond IMAP4rev1; nil is all that rex-mail uses
	TLS                *tls.Config // TLS from the first byte
	StartTLS           *tls.Config // offers STARTTLS
	// Session replaces behaviour of each new session.
	Session func(imapserver.SessionIMAP4rev2) imapserver.Session
	// Listener wraps the listener, to watch or reword what passes.
	Listener func(net.Listener) net.Listener
}

var seeded = []Folder{
	{Name: "Archive", Use: imap.MailboxAttrArchive},
	{Name: "INBOX"},
	{Name: "Lists"},
	{Name: "Projects/rex"},
	{Name: "Sent", Use: imap.MailboxAttrSent},
	{Name: "Trash", Use: imap.MailboxAttrTrash},
	{Name: samplesFolder},
	{Name: "Drafts", Use: imap.MailboxAttrDrafts},
}

// Server is a running server.
type Server struct {
	// User holds the mail.
	User *imapmemserver.User
	// SMTPPort is where the dev account sends mail on this machine, 0 if
	// nowhere. Set it before Config.
	SMTPPort int

	port     int
	username string
	password string
	server   *imapserver.Server
}

// Start serves freshly seeded mail on listen, a host:port on the loopback
// interface. Port 0 picks a free one.
func Start(listen string) (*Server, error) {
	s, err := New(listen, Options{Folders: seeded})
	if err != nil {
		return nil, err
	}
	if err := seed(s.User); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// New serves empty folders on listen.
func New(listen string, o Options) (*Server, error) {
	if o.Username == "" {
		o.Username, o.Password = Username, Password
	}
	if o.Caps == nil {
		o.Caps = []imap.Cap{imap.CapUIDPlus, imap.CapMove, imap.CapSpecialUse, imap.CapListExtended}
	}
	memory := imapmemserver.New()
	user := imapmemserver.NewUser(o.Username, o.Password)
	memory.AddUser(user)
	for _, f := range o.Folders {
		if err := user.Create(f.Name, nil); err != nil {
			return nil, err
		}
	}
	caps := imap.CapSet{imap.CapIMAP4rev1: {}}
	for _, c := range o.Caps {
		caps[c] = struct{}{}
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if o.TLS != nil {
		listener = tls.NewListener(listener, o.TLS)
	}
	if o.Listener != nil {
		listener = o.Listener(listener)
	}
	uses := slices.ContainsFunc(o.Folders, func(f Folder) bool { return f.Use != "" })
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			var session imapserver.SessionIMAP4rev2 = conforming{memory.NewSession().(imapserver.SessionIMAP4rev2)}
			if uses {
				session = listed{session, o.Folders}
			}
			if o.Session != nil {
				return o.Session(session), nil, nil
			}
			return session, nil, nil
		},
		Caps:         caps,
		TLSConfig:    o.StartTLS,
		InsecureAuth: o.StartTLS == nil,
		Logger:       log.New(io.Discard, "", 0),
	})
	go server.Serve(listener)
	return &Server{User: user, port: port, username: o.Username, password: o.Password, server: server}, nil
}

// Close stops the server and drops its connections.
func (s *Server) Close() error { return s.server.Close() }

// Addr is the server's host:port.
func (s *Server) Addr() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(s.port)) }

// Config is a configuration file for the server: the account "dev", and
// "wrong-password", which the server turns away.
func (s *Server) Config() string {
	file := "version = 1\n\n"
	for _, account := range []struct{ name, password string }{
		{"dev", s.password},
		{"wrong-password", "not-the-password"},
	} {
		file += fmt.Sprintf(`[[account]]
name = %q
email = %q
imap = { host = "127.0.0.1", port = %d, security = "insecure" }
password.command = ["echo", "%s"]

`, account.name, s.username, s.port, account.password)
		if s.SMTPPort != 0 && account.name == "dev" {
			file = strings.TrimSuffix(file, "\n") + fmt.Sprintf("smtp = { host = \"127.0.0.1\", port = %d, security = \"starttls\" }\n\n", s.SMTPPort)
		}
	}
	return file
}

// WriteConfig puts Config at path. The file appears there whole, to whoever
// waits for it.
func (s *Server) WriteConfig(path string) error {
	if err := os.WriteFile(path+".new", []byte(s.Config()), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

type listed struct {
	imapserver.SessionIMAP4rev2
	folders []Folder
}

func (l listed) List(w *imapserver.ListWriter, _ string, _ []string, _ *imap.ListOptions) error {
	for _, f := range l.folders {
		data := imap.ListData{Mailbox: f.Name, Delim: '/'}
		if f.Use != "" {
			data.Attrs = []imap.MailboxAttr{f.Use}
		}
		if err := w.WriteList(&data); err != nil {
			return err
		}
	}
	return nil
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

func (c conforming) Copy(set imap.NumSet, dest string) (*imap.CopyData, error) {
	data, err := c.SessionIMAP4rev2.Copy(set, dest)
	if data != nil && len(data.SourceUIDs) == 0 {
		data = nil
	}
	return data, err
}

func (c conforming) Move(w *imapserver.MoveWriter, set imap.NumSet, dest string) error {
	criteria := &imap.SearchCriteria{UID: []imap.UIDSet{append(imap.UIDSet(nil), set.(imap.UIDSet)...)}}
	found, err := c.Search(imapserver.NumKindUID, criteria, &imap.SearchOptions{})
	if err != nil || found.Count == 0 {
		return err
	}
	return c.SessionIMAP4rev2.Move(w, set, dest)
}

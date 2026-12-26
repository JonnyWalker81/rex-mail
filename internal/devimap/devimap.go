// Package devimap is an in-memory IMAP server with made-up mail, for running
// and testing rex-mail without a provider.
package devimap

import (
	"fmt"
	"io"
	"log"
	"net"
	"strconv"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

const (
	username = "dev@example.org"
	password = "dev-password"
)

// folders is what the server holds. The in-memory server cannot give a folder
// a special use, so LIST is answered from here.
var folders = []struct {
	name string
	use  imap.MailboxAttr
}{
	{name: "Archive", use: imap.MailboxAttrArchive},
	{name: "INBOX"},
	{name: "Lists"},
	{name: "Projects/rex"},
	{name: "Sent", use: imap.MailboxAttrSent},
	{name: "Trash", use: imap.MailboxAttrTrash},
	{name: samplesFolder},
}

// Server is a running server.
type Server struct {
	port   int
	server *imapserver.Server
}

// Start serves freshly seeded mail on listen, a host:port on the loopback
// interface. Port 0 picks a free one.
func Start(listen string) (*Server, error) {
	memory := imapmemserver.New()
	user := imapmemserver.NewUser(username, password)
	memory.AddUser(user)
	for _, f := range folders {
		if err := user.Create(f.name, nil); err != nil {
			return nil, err
		}
	}
	if err := seed(user); err != nil {
		return nil, err
	}

	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return session{memory.NewSession().(imapserver.SessionIMAP4rev2)}, nil, nil
		},
		Caps: imap.CapSet{
			imap.CapIMAP4rev1: {}, imap.CapUIDPlus: {}, imap.CapMove: {},
			imap.CapSpecialUse: {}, imap.CapListExtended: {},
		},
		InsecureAuth: true,
		Logger:       log.New(io.Discard, "", 0),
	})
	go server.Serve(listener)
	return &Server{port: listener.Addr().(*net.TCPAddr).Port, server: server}, nil
}

// Close stops the server and drops its connections.
func (s *Server) Close() error { return s.server.Close() }

// Addr is the server's host:port.
func (s *Server) Addr() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(s.port)) }

// Accounts is a configuration file for the server: the account "dev", and
// "wrong-password", which the server turns away.
func (s *Server) Accounts() string {
	file := "version = 1\n\n"
	for _, account := range []struct{ name, password string }{
		{"dev", password},
		{"wrong-password", "not-the-password"},
	} {
		file += fmt.Sprintf(`[[account]]
name = %q
email = %q
imap = { host = "127.0.0.1", port = %d, security = "insecure" }
password.command = ["echo", "%s"]

`, account.name, username, s.port, account.password)
	}
	return file
}

type session struct{ imapserver.SessionIMAP4rev2 }

func (session) List(w *imapserver.ListWriter, _ string, patterns []string, _ *imap.ListOptions) error {
	for _, f := range folders {
		data := imap.ListData{Mailbox: f.name, Delim: '/'}
		if f.use != "" {
			data.Attrs = []imap.MailboxAttr{f.use}
		}
		if err := w.WriteList(&data); err != nil {
			return err
		}
	}
	return nil
}

package devimap

import (
	"bytes"
	"fmt"
	"maps"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
)

// Far is what makes a server on this machine behave like a busy provider's.
type Far struct {
	// RoundTrip is the time from a command to the start of its answer. A new
	// connection takes two more, for TCP and TLS.
	RoundTrip time.Duration
	Bandwidth int           // bytes per second to the client, 0 for no limit
	SignIn    time.Duration // to check a password
	Status    time.Duration // to answer one STATUS
	Search    time.Duration // to answer one SEARCH
	// Connections is how many can be signed in at once, 0 for no limit.
	Connections int

	Messages int // in the inbox
	Folders  int // in all
}

// Provider is roughly Gmail as seen from far away, with a big account.
var Provider = Far{
	RoundTrip: 100 * time.Millisecond, Bandwidth: 2 << 20,
	SignIn: 500 * time.Millisecond, Status: 15 * time.Millisecond,
	Connections: 15, Messages: 50_000, Folders: 65,
}

// Traffic is what clients have asked of a server.
type Traffic struct {
	Connections, Open, Most int            // signed in: in all, now, and at once
	Refused                 int            // sign-ins over the limit
	Trips                   int            // times that a client sent something after an answer
	Bytes                   int            // to the clients
	Commands                map[string]int // by name
}

// FarServer is a Server with the manners of a Far.
type FarServer struct {
	*Server
	far Far

	mu      sync.Mutex
	traffic Traffic
	conns   []*farConn
	stuck   int // sign-ins to leave unanswered
}

// StartFar serves f.Messages messages in an inbox, the newest of them unread,
// among f.Folders folders.
func StartFar(listen string, f Far) (*FarServer, error) {
	folders := []Folder{
		{Name: "INBOX"},
		{Name: "[Gmail]/All Mail", Use: imap.MailboxAttrAll},
		{Name: "[Gmail]/Sent Mail", Use: imap.MailboxAttrSent},
		{Name: "[Gmail]/Trash", Use: imap.MailboxAttrTrash},
	}
	for i := len(folders); i < f.Folders; i++ {
		folders = append(folders, Folder{Name: fmt.Sprintf("Label %02d", i)})
	}
	s := &FarServer{far: f, traffic: Traffic{Commands: map[string]int{}}}
	server, err := New(listen, Options{
		Folders: folders,
		Session: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
			return &farSession{SessionIMAP4rev2: inner, server: s}
		},
		Listener: func(l net.Listener) net.Listener { return farListener{l, s} },
	})
	if err != nil {
		return nil, err
	}
	s.Server = server
	now := time.Now()
	for i := range f.Messages {
		age := time.Duration(f.Messages-i) * 10 * time.Minute
		var flags []imap.Flag
		if i < f.Messages-20 {
			flags = []imap.Flag{imap.FlagSeen}
		}
		raw := fmt.Sprintf("From: Sender %d <sender%d@example.org>\r\nTo: %s\r\nSubject: Message %d\r\nDate: %s\r\n\r\nThe body of message %d.\r\n",
			i%97, i%97, username, i+1, now.Add(-age).Format(time.RFC1123Z), i+1)
		if _, err := s.User.Append("INBOX", bytes.NewReader([]byte(raw)), &imap.AppendOptions{Flags: flags, Time: now.Add(-age)}); err != nil {
			s.Close()
			return nil, err
		}
	}
	return s, nil
}

// FarConfig is a configuration file with an account on each server, named "a0"
// and up.
func FarConfig(servers []*FarServer) string {
	file := "version = 1\n"
	for i, s := range servers {
		_, account, _ := strings.Cut(s.Config(), "[[account]]")
		account, _, _ = strings.Cut(account, "[[account]]")
		file += "\n[[account]]" + strings.Replace(account, `"dev"`, fmt.Sprintf(`"a%d"`, i), 1)
	}
	return file
}

// StartProviders is n servers like f, all but the first with little mail.
func StartProviders(n int, f Far) ([]*FarServer, error) {
	var servers []*FarServer
	for range n {
		s, err := StartFar("127.0.0.1:0", f)
		if err != nil {
			return servers, err
		}
		servers = append(servers, s)
		f.Messages = min(f.Messages, 100)
	}
	return servers, nil
}

// Traffic returns what has been asked since the last call. Open connections
// stay counted.
func (s *FarServer) Traffic() Traffic {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.traffic
	t.Commands = maps.Clone(t.Commands)
	s.traffic = Traffic{Open: t.Open, Most: t.Open, Commands: map[string]int{}}
	return t
}

// Deliver puts a new message in the inbox.
func (s *FarServer) Deliver(subject string) error {
	raw := "From: Late <late@example.org>\r\nSubject: " + subject + "\r\n\r\nJust in.\r\n"
	_, err := s.User.Append("INBOX", bytes.NewReader([]byte(raw)), &imap.AppendOptions{Time: time.Now()})
	return err
}

// Mute has nothing more come over the connections that are open, as when a
// network drops them without a word.
func (s *FarServer) Mute() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.muted.Store(true)
	}
}

// StickSignIns leaves the next n sign-ins without an answer.
func (s *FarServer) StickSignIns(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stuck = n
}

type farSession struct {
	imapserver.SessionIMAP4rev2
	server   *FarServer
	signedIn bool
}

func (s *farSession) Login(username, password string) error {
	time.Sleep(s.server.far.SignIn)
	s.server.mu.Lock()
	defer s.server.mu.Unlock()
	if s.server.stuck > 0 {
		s.server.stuck--
		s.server.mu.Unlock()
		select {}
	}
	t := &s.server.traffic
	if limit := s.server.far.Connections; limit > 0 && t.Open >= limit {
		t.Refused++
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAlert, Text: "Too many simultaneous connections. (Failure)"}
	}
	if err := s.SessionIMAP4rev2.Login(username, password); err != nil {
		return err
	}
	s.signedIn = true
	t.Connections++
	t.Open++
	t.Most = max(t.Most, t.Open)
	return nil
}

func (s *farSession) Status(folder string, options *imap.StatusOptions) (*imap.StatusData, error) {
	time.Sleep(s.server.far.Status)
	return s.SessionIMAP4rev2.Status(folder, options)
}

func (s *farSession) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	time.Sleep(s.server.far.Search)
	return s.SessionIMAP4rev2.Search(kind, criteria, options)
}

func (s *farSession) Close() error {
	if s.signedIn {
		s.server.mu.Lock()
		s.server.traffic.Open--
		s.server.mu.Unlock()
	}
	return s.SessionIMAP4rev2.Close()
}

type farListener struct {
	net.Listener
	server *FarServer
}

func (l farListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	c := &farConn{Conn: conn, server: l.server, in: make(chan packet, 1024), out: make(chan packet, 1024), closed: make(chan struct{})}
	l.server.mu.Lock()
	l.server.conns = append(l.server.conns, c)
	l.server.mu.Unlock()
	c.free = time.Now().Add(2 * l.server.far.RoundTrip)
	go c.receive()
	go c.send()
	return c, nil
}

// packet is bytes on their way, or the end of them.
type packet struct {
	data []byte
	err  error
	due  time.Time
}

// farConn holds what passes for half a round trip each way.
type farConn struct {
	net.Conn
	server *FarServer

	in, out chan packet
	rest    []byte // of the packet being read
	free    time.Time

	muted  atomic.Bool
	once   sync.Once
	closed chan struct{}

	mu       sync.Mutex
	answered bool // the client has been sent something since it last sent
}

func (c *farConn) receive() {
	for {
		data := make([]byte, 32<<10)
		n, err := c.Conn.Read(data)
		c.count(data[:n])
		select {
		case c.in <- packet{data[:n], err, time.Now().Add(c.server.far.RoundTrip / 2)}:
		case <-c.closed:
			return
		}
		if err != nil {
			return
		}
	}
}

// count takes in what a client sent. Its commands hold no literals.
func (c *farConn) count(data []byte) {
	if len(data) == 0 {
		return
	}
	c.mu.Lock()
	trip := c.answered
	c.answered = false
	c.mu.Unlock()
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	if trip {
		c.server.traffic.Trips++
	}
	for line := range strings.Lines(string(data)) {
		words := strings.Fields(line)
		if len(words) < 2 {
			continue // DONE
		}
		name := words[1]
		if name == "UID" && len(words) > 2 {
			name += " " + words[2]
		}
		c.server.traffic.Commands[name]++
	}
}

func (c *farConn) Read(p []byte) (int, error) {
	if len(c.rest) == 0 {
		select {
		case next := <-c.in:
			time.Sleep(time.Until(next.due))
			if len(next.data) == 0 {
				c.Close() // nothing follows, whoever reads again
				return 0, next.err
			}
			c.rest = next.data
		case <-c.closed:
			return 0, net.ErrClosed
		}
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

func (c *farConn) Write(p []byte) (int, error) {
	c.server.mu.Lock()
	c.server.traffic.Bytes += len(p)
	c.server.mu.Unlock()
	if now := time.Now(); c.free.Before(now) {
		c.free = now
	}
	if c.server.far.Bandwidth > 0 {
		c.free = c.free.Add(time.Duration(len(p)) * time.Second / time.Duration(c.server.far.Bandwidth))
	}
	select {
	case c.out <- packet{data: bytes.Clone(p), due: c.free.Add(c.server.far.RoundTrip / 2)}:
		return len(p), nil
	case <-c.closed:
		return 0, net.ErrClosed
	}
}

func (c *farConn) send() {
	for {
		select {
		case next := <-c.out:
			time.Sleep(time.Until(next.due))
			c.mu.Lock()
			c.answered = true
			c.mu.Unlock()
			if c.muted.Load() {
				continue
			}
			if _, err := c.Conn.Write(next.data); err != nil {
				c.Close()
				return
			}
		case <-c.closed:
			return
		}
	}
}

func (c *farConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// The delay makes the server's own deadlines meaningless.
func (*farConn) SetDeadline(time.Time) error      { return nil }
func (*farConn) SetReadDeadline(time.Time) error  { return nil }
func (*farConn) SetWriteDeadline(time.Time) error { return nil }

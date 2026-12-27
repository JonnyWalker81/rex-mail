// Package devsmtp is an SMTP server that delivers nothing: it keeps what it is
// sent in memory, for running and testing rex-mail without a provider. It
// serves the loopback interface only.
package devsmtp

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"rex-mail/internal/devimap"
)

// Message is one that the server accepted.
type Message struct {
	From string   // of the envelope
	To   []string // of the envelope
	Data []byte
}

// Options says how the server behaves. The zero value offers STARTTLS to the dev
// account and takes everything.
type Options struct {
	Username, Password string // the dev account's when empty
	TLS                bool   // TLS from the first byte
	Plaintext          bool   // no encryption and no STARTTLS
	MaxBytes           int64  // the largest message, 0 for any
	Reject             []string
	// Received hears of each message. An error from it is the server's answer
	// to that message, which is then not kept.
	Received func(Message) error
}

// Server is a running server.
type Server struct {
	options Options
	addr    *net.TCPAddr
	server  *smtp.Server
	cert    []byte // PEM
	roots   *x509.CertPool

	mu       sync.Mutex
	messages []Message
	logins   int
}

// New serves listen, a host:port on the loopback interface, with a certificate
// of its own. Port 0 picks a free one.
func New(listen string, o Options) (*Server, error) {
	if o.Username == "" {
		o.Username, o.Password = devimap.Username, devimap.Password
	}
	cert, certPEM, err := selfSigned()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	addr := listener.Addr().(*net.TCPAddr)
	if !addr.IP.IsLoopback() {
		listener.Close()
		return nil, fmt.Errorf("devsmtp: %s is not a loopback address", listen)
	}
	s := &Server{options: o, addr: addr, cert: certPEM, roots: x509.NewCertPool()}
	s.roots.AppendCertsFromPEM(certPEM)

	s.server = smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) { return &session{s: s}, nil }))
	s.server.Domain = "localhost"
	s.server.MaxMessageBytes = o.MaxBytes
	s.server.ErrorLog = log.New(io.Discard, "", 0)
	s.server.AllowInsecureAuth = o.Plaintext
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}}
	switch {
	case o.TLS:
		listener = tls.NewListener(listener, tlsConfig)
	case !o.Plaintext:
		s.server.TLSConfig = tlsConfig
	}
	go s.server.Serve(listener)
	return s, nil
}

// Close stops the server and drops its connections.
func (s *Server) Close() error { return s.server.Close() }

// Port is the port that the server listens on.
func (s *Server) Port() int { return s.addr.Port }

// CertPEM is the server's certificate, for a client to trust.
func (s *Server) CertPEM() []byte { return s.cert }

// ClientTLS trusts the server's certificate and no other.
func (s *Server) ClientTLS() *tls.Config { return &tls.Config{RootCAs: s.roots} }

// Messages is what the server has accepted, oldest first.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.messages)
}

// Logins is how many times a client has tried to sign in.
func (s *Server) Logins() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logins
}

type session struct {
	s       *Server
	signed  bool
	message Message
}

func (*session) AuthMechanisms() []string { return []string{sasl.Plain} }

func (c *session) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, username, password string) error {
		c.s.mu.Lock()
		c.s.logins++
		c.s.mu.Unlock()
		if username != c.s.options.Username || password != c.s.options.Password {
			return smtp.ErrAuthFailed
		}
		c.signed = true
		return nil
	}), nil
}

func (c *session) Mail(from string, _ *smtp.MailOptions) error {
	if !c.signed {
		return smtp.ErrAuthRequired
	}
	c.message = Message{From: from}
	return nil
}

func (c *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if slices.Contains(c.s.options.Reject, to) {
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "no such user here"}
	}
	c.message.To = append(c.message.To, to)
	return nil
}

func (c *session) Data(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	message := c.message
	message.Data = data
	if c.s.options.Received != nil {
		if err := c.s.options.Received(message); err != nil {
			return err
		}
	}
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.messages = append(c.s.messages, message)
	return nil
}

func (c *session) Reset()        { c.message = Message{} }
func (c *session) Logout() error { return nil }

// selfSigned makes a certificate for this machine that signs itself.
func selfSigned() (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(0, 1, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

// Package imap is the mail.Backend for an IMAP server.
package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
)

// Backend talks to one account over a main connection, and each watch over one
// of its own.
type Backend struct {
	account config.Account
	tls     *tls.Config

	timing timing

	main   *lane // for what the user waits for and for changes, which stay in order
	counts *lane // for Folders and Append; main unless SeparateCounts gave it another

	life context.Context // ends at Close
	end  context.CancelFunc
}

type session struct {
	client *imapclient.Client
	conn   *heardConn // the TCP connection, closed to abandon a command
	wire   *wire      // nil under STARTTLS, where the client does the encrypting
}

var errClosed = fmt.Errorf("%w: backend closed", mail.ErrOffline)

// New returns a backend for account. A nil tlsConfig trusts the system's roots.
func New(account config.Account, tlsConfig *tls.Config) *Backend {
	life, end := context.WithCancel(context.Background())
	timing := defaultTiming
	if account.CheckInterval > 0 {
		timing.poll = account.CheckInterval
	}
	main := newLane()
	return &Backend{account: account, tls: tlsConfig, timing: timing, main: main, counts: main, life: life, end: end}
}

// SeparateCounts has Folders and Append use a second connection, so that neither
// counting the messages of many folders nor filing a large one holds up another
// call. Call it before any other.
func (b *Backend) SeparateCounts() { b.counts = newLane() }

// lanes are the connections for calls.
func (b *Backend) lanes() []*lane {
	if b.counts == b.main {
		return []*lane{b.main}
	}
	return []*lane{b.main, b.counts}
}

// Close ends calls in progress and watches, and drops the connections.
func (b *Backend) Close() error {
	b.end()
	for _, l := range b.lanes() {
		l.turn <- struct{}{}
		l.drop()
		<-l.turn
	}
	return nil
}

// unrepeatable marks a failure after a step that must not run twice.
type unrepeatable struct{ error }

func (u unrepeatable) Unwrap() error { return u.error }

// lost reports whether err means the connection is unusable, as opposed to the
// server or this package refusing the request.
func lost(err error) bool {
	var reply *imap.Error
	return err != nil && !errors.As(err, &reply) && !errors.Is(err, mail.ErrStale) && !errors.Is(err, mail.ErrNotFound) &&
		!errors.Is(err, errNoText)
}

// connect signs in on a new connection. handler, which may be nil, hears what
// the server says unasked.
func (b *Backend) connect(ctx context.Context, handler *imapclient.UnilateralDataHandler) (*session, error) {
	// The password comes first: its command may wait on a prompt, and servers
	// drop connections that sit unauthenticated.
	read := b.stage(ctx, "the password")
	password, err := b.account.Password(ctx)
	read()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", mail.ErrAuth, err)
	}
	ctx, cancel := context.WithTimeoutCause(ctx, b.timing.signIn, fmt.Errorf("%s %w within %s", b.account.Host, errSlow, b.timing.signIn))
	defer cancel()
	dialed := b.stage(ctx, "a connection to %s", b.account.Host)
	dialer := net.Dialer{}
	plain, err := dialer.DialContext(ctx, "tcp", b.account.Addr())
	dialed()
	if err != nil {
		return nil, unreachable(ctx, err)
	}
	conn := newHeardConn(plain)
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	greeted := b.stage(ctx, "%s to greet", b.account.Host)
	client, wire, err := b.greet(ctx, conn, handler)
	greeted()
	if err != nil {
		conn.Close()
		return nil, unreachable(ctx, err)
	}
	signedIn := b.stage(ctx, "%s to sign in", b.account.Host)
	err = client.Login(b.account.Username, password.Reveal()).Wait()
	signedIn()
	if err != nil {
		client.Close()
		if ctx.Err() != nil {
			return nil, unreachable(ctx, err)
		}
		return nil, loginError(err, password)
	}
	return &session{client: client, conn: conn, wire: wire}, nil
}

// unreachable is why a connection could not be made, which is that ctx ended if
// it has.
func unreachable(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	return fmt.Errorf("%w: %w", mail.ErrOffline, err)
}

// errSlow is a sign-in that took longer than timing.signIn.
var errSlow = errors.New("gave no answer")

// errFull is a sign-in refused for the number of connections that are open.
var errFull = fmt.Errorf("%w: too many connections", mail.ErrOffline)

// greet secures conn as the account asks and reads the server's greeting.
func (b *Backend) greet(ctx context.Context, conn net.Conn, handler *imapclient.UnilateralDataHandler) (*imapclient.Client, *wire, error) {
	options := &imapclient.Options{
		WordDecoder:           &mime.WordDecoder{CharsetReader: charset.Reader},
		UnilateralDataHandler: handler,
	}
	tlsConfig := b.tls.Clone()
	if tlsConfig == nil {
		tlsConfig = &tls.Config{}
	}
	if tlsConfig.ServerName == "" {
		tlsConfig.ServerName = b.account.Host
	}

	var client *imapclient.Client
	var editable *wire
	switch b.account.Security {
	case config.TLS:
		secured := tls.Client(conn, tlsConfig)
		if err := secured.HandshakeContext(ctx); err != nil {
			return nil, nil, err
		}
		editable = &wire{Conn: secured}
		client = imapclient.New(editable, options)
	case config.StartTLS:
		options.TLSConfig = tlsConfig
		var err error
		if client, err = imapclient.NewStartTLS(conn, options); err != nil {
			return nil, nil, err
		}
	case config.Insecure:
		editable = &wire{Conn: conn}
		client = imapclient.New(editable, options)
	}
	if err := client.WaitGreeting(); err != nil {
		client.Close()
		return nil, nil, err
	}
	return client, editable, nil
}

// loginError classifies a failed LOGIN. A server may quote the command back, so
// the password is cut out of its text, both as typed and as sent on the wire.
func loginError(err error, password config.Password) error {
	var reply *imap.Error
	if !errors.As(err, &reply) {
		return fmt.Errorf("%w: %w", mail.ErrOffline, err)
	}
	kind := mail.ErrAuth
	switch {
	case reply.Code == imap.ResponseCodeUnavailable:
		kind = mail.ErrOffline
	// Gmail says "Too many simultaneous connections."
	case reply.Code == imap.ResponseCodeLimit, strings.Contains(strings.ToLower(reply.Text), "too many simultaneous connections"):
		kind = errFull
	}
	secret := password.Reveal()
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(secret)
	text := strings.NewReplacer(quoted, "[redacted]", secret, "[redacted]").Replace(reply.Text)
	return fmt.Errorf("%w: server said %q", kind, text)
}

// missing marks the server's "no such mailbox" replies as ErrNotFound.
func missing(err error) error {
	var reply *imap.Error
	if errors.As(err, &reply) && (reply.Code == imap.ResponseCodeNonExistent || reply.Code == imap.ResponseCodeTryCreate) {
		return fmt.Errorf("%w: %w", mail.ErrNotFound, err)
	}
	return err
}

func selectFolder(client *imapclient.Client, folder string, readOnly bool) (*imap.SelectData, error) {
	return selected(folder, client.Select(folder, &imap.SelectOptions{ReadOnly: readOnly}))
}

// selected waits for a folder to be selected.
func selected(folder string, command *imapclient.SelectCommand) (*imap.SelectData, error) {
	data, err := command.Wait()
	var reply *imap.Error
	// Not every server says why a SELECT failed, so any NO counts.
	if errors.As(err, &reply) && reply.Type == imap.StatusResponseTypeNo {
		return nil, fmt.Errorf("%w: %q: %w", mail.ErrNotFound, folder, err)
	}
	return data, err
}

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
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/stopwatch"
)

// Backend talks to one account over one connection, opened on first use and
// reopened after it drops.
type Backend struct {
	account config.Account
	tls     *tls.Config

	timing timing // of watches

	lock    chan struct{} // held by the call using session
	session *session      // nil while disconnected

	life context.Context // ends at Close
	end  context.CancelFunc
}

type session struct {
	client *imapclient.Client
	conn   net.Conn // the TCP connection, closed to abandon a command
	wire   *wire    // nil under STARTTLS, where the client does the encrypting
}

var errClosed = fmt.Errorf("%w: backend closed", mail.ErrOffline)

// New returns a backend for account. A nil tlsConfig trusts the system's roots.
func New(account config.Account, tlsConfig *tls.Config) *Backend {
	life, end := context.WithCancel(context.Background())
	timing := defaultTiming
	if account.CheckInterval > 0 {
		timing.poll = account.CheckInterval
	}
	return &Backend{account: account, tls: tlsConfig, timing: timing, lock: make(chan struct{}, 1), life: life, end: end}
}

// Close ends calls in progress and watches, and drops the connections.
func (b *Backend) Close() error {
	b.end()
	b.lock <- struct{}{}
	defer func() { <-b.lock }()
	b.drop()
	return nil
}

func (b *Backend) drop() {
	if b.session != nil {
		b.session.client.Close()
		b.session = nil
	}
}

// do runs op on a live connection, one caller at a time. If the connection
// turns out to be dead, it reconnects and runs op once more.
func (b *Backend) do(ctx context.Context, op func(*imapclient.Client) error) error {
	return b.doSession(ctx, func(s *session) error { return op(s.client) })
}

func (b *Backend) doSession(ctx context.Context, op func(*session) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer context.AfterFunc(b.life, func() { cancel(errClosed) })()

	waited := stopwatch.Start("%s: wait for the connection", b.account.Name)
	select {
	case b.lock <- struct{}{}:
		waited()
		defer func() { <-b.lock }()
	case <-ctx.Done():
		return fmt.Errorf("imap: %w", context.Cause(ctx))
	}
	if b.life.Err() != nil {
		return errClosed
	}
	// Going on would close a healthy connection to abandon the first command.
	if ctx.Err() != nil {
		return fmt.Errorf("imap: %w", context.Cause(ctx))
	}

	for retried := false; ; retried = true {
		if b.session == nil {
			s, err := b.connect(ctx, nil)
			switch {
			case err != nil && ctx.Err() != nil:
				return fmt.Errorf("imap: %w", context.Cause(ctx))
			case err != nil:
				return err
			}
			b.session = s
		}
		conn := b.session.conn
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		err := op(b.session)
		if !stop() || lost(err) {
			b.drop()
		}
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return fmt.Errorf("imap: %w", context.Cause(ctx))
		case !lost(err):
			return fmt.Errorf("imap: %w", err)
		case retried || errors.As(err, new(unrepeatable)):
			return fmt.Errorf("%w: %w", mail.ErrOffline, err)
		}
	}
}

// unrepeatable marks a failure after a step that must not run twice.
type unrepeatable struct{ error }

func (u unrepeatable) Unwrap() error { return u.error }

// lost reports whether err means the connection is unusable, as opposed to the
// server or this package refusing the request.
func lost(err error) bool {
	var reply *imap.Error
	return err != nil && !errors.As(err, &reply) && !errors.Is(err, mail.ErrStale) && !errors.Is(err, mail.ErrNotFound)
}

// connect signs in on a new connection. handler, which may be nil, hears what
// the server says unasked.
func (b *Backend) connect(ctx context.Context, handler *imapclient.UnilateralDataHandler) (*session, error) {
	// The password comes first: its command may wait on a prompt, and servers
	// drop connections that sit unauthenticated.
	read := stopwatch.Start("%s: password", b.account.Name)
	password, err := b.account.Password(ctx)
	read()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", mail.ErrAuth, err)
	}
	dialer := net.Dialer{Timeout: 30 * time.Second}
	dialed := stopwatch.Start("%s: connect", b.account.Name)
	conn, err := dialer.DialContext(ctx, "tcp", b.account.Addr())
	dialed()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", mail.ErrOffline, err)
	}
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	greeted := stopwatch.Start("%s: TLS and greeting", b.account.Name)
	client, wire, err := b.greet(ctx, conn, handler)
	greeted()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("%w: %w", mail.ErrOffline, err)
	}
	signedIn := stopwatch.Start("%s: sign in", b.account.Name)
	err = client.Login(b.account.Username, password.Reveal()).Wait()
	signedIn()
	if err != nil {
		client.Close()
		return nil, loginError(err, password)
	}
	return &session{client: client, conn: conn, wire: wire}, nil
}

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
	if reply.Code == imap.ResponseCodeUnavailable {
		kind = mail.ErrOffline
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
	selected := stopwatch.Start("select %q", folder)
	data, err := client.Select(folder, &imap.SelectOptions{ReadOnly: readOnly}).Wait()
	selected()
	var reply *imap.Error
	// Not every server says why a SELECT failed, so any NO counts.
	if errors.As(err, &reply) && reply.Type == imap.StatusResponseTypeNo {
		return nil, fmt.Errorf("%w: %q: %w", mail.ErrNotFound, folder, err)
	}
	return data, err
}

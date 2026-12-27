// Package smtp sends an account's mail through its submission server. The
// connection is always TLS with a checked certificate, from the first byte or
// after STARTTLS, and the password goes over nothing else.
//
// Errors are the mail package's where one fits. None holds the password or any
// of the message.
package smtp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

const (
	connectTimeout    = time.Minute // to connect, secure the connection and sign in
	commandTimeout    = time.Minute
	submissionTimeout = 5 * time.Minute // to answer once the message is in
	sendTimeout       = 15 * time.Minute
)

// ErrNoServer means the account has no smtp table.
var ErrNoServer = errors.New("the account has no smtp table, so it cannot send")

// DeferredError is a refusal that the server expects to pass, a reply of 4xx. It
// is a mail.ErrOffline. Said is all that the server said, cleaned. That may quote
// the message, so Error leaves out what was said of its content.
type DeferredError struct {
	Said string
	Err  error
}

func (e *DeferredError) Error() string { return e.Err.Error() }
func (e *DeferredError) Unwrap() error { return e.Err }

// Send hands message to the account's server, from one address to the
// recipients. Unless every recipient is accepted, nothing is sent. A nil
// tlsConfig trusts the system's roots.
func Send(ctx context.Context, account config.Account, tlsConfig *tls.Config, from string, recipients []string, message []byte) error {
	if len(recipients) == 0 {
		return errors.New("smtp: no recipient")
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	c, err := signIn(ctx, account, tlsConfig)
	if err != nil {
		return err
	}
	defer c.close()

	if limit, ok := c.client.MaxMessageSize(); ok && limit > 0 && len(message) > limit {
		return fmt.Errorf("smtp: %w: %d bytes, and it takes %d", mail.ErrTooLarge, len(message), limit)
	}
	if err := c.client.Mail(from, &smtp.MailOptions{Size: int64(len(message))}); err != nil {
		return c.failed(ctx, "MAIL FROM <"+from+">", err)
	}
	var rejected []error
	for _, to := range recipients {
		err := c.client.Rcpt(to, nil)
		var reply *smtp.SMTPError
		switch {
		case err == nil:
		case errors.As(err, &reply) && reply.Code >= 500:
			rejected = append(rejected, fmt.Errorf("<%s>: %s", to, c.said(reply)))
		default:
			return c.failed(ctx, "RCPT TO <"+to+">", err)
		}
	}
	if rejected != nil {
		return fmt.Errorf("smtp: %w: %w", mail.ErrRejected, errors.Join(rejected...))
	}

	data, err := c.client.Data()
	if err != nil {
		return c.failed(ctx, "DATA", err)
	}
	// Until the closing dot is written the server has nothing to deliver.
	if _, err := bytes.NewReader(message).WriteTo(data); err != nil {
		return c.failed(ctx, "DATA", err)
	}
	if _, err := data.CloseWithResponse(); err != nil {
		var reply *smtp.SMTPError
		if !errors.As(err, &reply) {
			return fmt.Errorf("smtp: %w: %w", mail.ErrUnconfirmed, cause(ctx, clean(c.secrets.Replace(err.Error()))))
		}
		// A refusal of the content may quote it, so only the codes are kept.
		err := c.failed(ctx, "the message", &smtp.SMTPError{Code: reply.Code, EnhancedCode: reply.EnhancedCode})
		var deferred *DeferredError
		if errors.As(err, &deferred) {
			deferred.Said = c.said(reply)
		}
		return err
	}
	c.client.Quit() // it is sent, whatever QUIT meets
	return nil
}

// Check signs in and signs out again, sending nothing.
func Check(ctx context.Context, account config.Account, tlsConfig *tls.Config) error {
	c, err := signIn(ctx, account, tlsConfig)
	if err != nil {
		return err
	}
	defer c.close()
	if err := c.client.Quit(); err != nil {
		return c.failed(ctx, "QUIT", err)
	}
	return nil
}

type conn struct {
	client  *smtp.Client
	secrets *strings.Replacer // takes the password out of what a server says
	stop    func() bool       // of closing the connection when ctx ends
}

func (c *conn) close() {
	c.stop()
	c.client.Close()
}

func signIn(ctx context.Context, account config.Account, tlsConfig *tls.Config) (*conn, error) {
	server := account.SMTP
	if server == nil {
		return nil, fmt.Errorf("smtp: account %q: %w", account.Name, ErrNoServer)
	}
	// The password comes first: its command may wait on a prompt, and servers
	// drop connections that sit unauthenticated.
	password, err := account.SMTPPassword(ctx)
	if err != nil {
		return nil, fmt.Errorf("smtp: %w: %w", mail.ErrAuth, err)
	}

	connecting, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	var dialer net.Dialer
	tcp, err := dialer.DialContext(connecting, "tcp", server.Addr())
	if err != nil {
		return nil, fmt.Errorf("smtp: %w: %w", mail.ErrOffline, cause(ctx, err))
	}
	stopConnecting := context.AfterFunc(connecting, func() { tcp.Close() })
	defer stopConnecting()

	client, err := secure(connecting, tcp, server, tlsConfig)
	if err != nil {
		tcp.Close()
		// What a server says here has not been authenticated.
		return nil, fmt.Errorf("smtp: %w: %w", mail.ErrOffline, cause(connecting, clean(err.Error())))
	}
	client.CommandTimeout, client.SubmissionTimeout = commandTimeout, submissionTimeout

	secret := password.Reveal()
	encode := base64.StdEncoding.EncodeToString
	c := &conn{client: client, secrets: strings.NewReplacer(
		encode([]byte("\x00"+server.Username+"\x00"+secret)), "[redacted]",
		encode([]byte(secret)), "[redacted]",
		secret, "[redacted]",
	)}
	// From here the connection lives as long as ctx, not as connecting.
	c.stop = context.AfterFunc(ctx, func() { tcp.Close() })

	if !client.SupportsAuth(sasl.Plain) {
		c.close()
		return nil, fmt.Errorf("smtp: %w: %s does not offer AUTH PLAIN", mail.ErrAuth, server.Addr())
	}
	if err := client.Auth(sasl.NewPlainClient("", server.Username, secret)); err != nil {
		defer c.close()
		return nil, c.failed(connecting, "AUTH", err)
	}
	return c, nil
}

// secure returns a client whose connection is encrypted, or fails.
func secure(ctx context.Context, tcp net.Conn, server *config.SMTP, tlsConfig *tls.Config) (*smtp.Client, error) {
	tlsConfig = tlsConfig.Clone()
	if tlsConfig == nil {
		tlsConfig = &tls.Config{}
	}
	if tlsConfig.ServerName == "" {
		tlsConfig.ServerName = server.Host
	}
	switch server.Security {
	case config.TLS:
		secured := tls.Client(tcp, tlsConfig)
		if err := secured.HandshakeContext(ctx); err != nil {
			return nil, err
		}
		return smtp.NewClient(secured), nil
	case config.StartTLS:
		// Fails if the server does not offer STARTTLS.
		client, err := smtp.NewClientStartTLS(tcp, tlsConfig)
		if err != nil {
			return nil, err
		}
		// Says EHLO again, which also runs the handshake and checks the
		// certificate.
		if err := client.Noop(); err != nil {
			client.Close()
			return nil, err
		}
		return client, nil
	}
	return nil, errors.New("mail is only sent encrypted")
}

// clean is an error that says text, without the control characters that a
// server may have put in it.
func clean(text string) error { return errors.New(term.Clean(text, ' ')) }

// cause is why ctx ended, if it did, and else err.
func cause(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// said is what the server answered, without the password.
func (c *conn) said(reply *smtp.SMTPError) string {
	code := fmt.Sprint(reply.Code)
	if e := reply.EnhancedCode; e[0] > 0 {
		code += fmt.Sprintf(" %d.%d.%d", e[0], e[1], e[2])
	}
	if text := c.secrets.Replace(term.Clean(reply.Message, ' ')); text != "" {
		code += " " + text
	}
	return code
}

// failed classifies the failure of a step.
func (c *conn) failed(ctx context.Context, step string, err error) error {
	var reply *smtp.SMTPError
	if !errors.As(err, &reply) {
		// Not an answer: ctx ended, or the connection broke. A garbled line
		// from the server is quoted in the error, so that is cleaned too.
		if ctx.Err() == nil {
			err = clean(c.secrets.Replace(err.Error()))
		}
		return fmt.Errorf("smtp: %s: %w: %w", step, mail.ErrOffline, cause(ctx, err))
	}
	enhanced := reply.EnhancedCode
	var kind error
	switch {
	case reply.Code == 552 || enhanced == smtp.EnhancedCode{5, 3, 4} || enhanced == smtp.EnhancedCode{5, 2, 3}:
		kind = mail.ErrTooLarge
	case reply.Code < 500: // try again later
		return &DeferredError{Said: c.said(reply), Err: fmt.Errorf("smtp: %s: %w: server said %s", step, mail.ErrOffline, c.said(reply))}
	case step == "AUTH" || reply.Code == 530 || reply.Code == 535:
		kind = mail.ErrAuth
	default:
		return fmt.Errorf("smtp: %s: server said %s", step, c.said(reply))
	}
	return fmt.Errorf("smtp: %s: %w: server said %s", step, kind, c.said(reply))
}

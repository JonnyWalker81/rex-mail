package smtp_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gosmtp "github.com/emersion/go-smtp"

	"rex-mail/internal/config"
	"rex-mail/internal/devsmtp"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/smtp"
)

const secret = "s3cret-pass"

var message = []byte("From: me@example.org\r\nSubject: hi\r\n\r\nPRIVATE-BODY\r\n.\r\n..two\r\n")

func start(t *testing.T, o devsmtp.Options) (*devsmtp.Server, config.Account) {
	t.Helper()
	o.Username, o.Password = "me@example.org", secret
	server, err := devsmtp.New("127.0.0.1:0", o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	security := config.StartTLS
	if o.TLS {
		security = config.TLS
	}
	t.Setenv("SMTP_TEST_PW", secret)
	return server, config.Account{Name: "test", SMTP: &config.SMTP{
		Server: config.Server{Host: "127.0.0.1", Port: uint16(server.Port()), Username: "me@example.org", Security: security},
		Secret: config.Env("SMTP_TEST_PW"),
	}}
}

// private fails the test if err tells the password or the message.
func private(t *testing.T, err error) {
	t.Helper()
	if err != nil && (strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "PRIVATE")) {
		t.Errorf("error leaks: %v", err)
	}
}

func TestSendArrivesAsGiven(t *testing.T) {
	for name, implicit := range map[string]bool{"starttls": false, "tls": true} {
		t.Run(name, func(t *testing.T) {
			server, account := start(t, devsmtp.Options{TLS: implicit})
			to := []string{"a@example.org", "hidden@example.org"}
			if err := smtp.Send(context.Background(), account, server.ClientTLS(), "me@example.org", to, message); err != nil {
				t.Fatal(err)
			}
			got := server.Messages()
			if len(got) != 1 || got[0].From != "me@example.org" || strings.Join(got[0].To, " ") != strings.Join(to, " ") ||
				string(got[0].Data) != string(message) {
				t.Errorf("received %+q", got)
			}
			if err := smtp.Check(context.Background(), account, server.ClientTLS()); err != nil || len(server.Messages()) != 1 {
				t.Errorf("check: %v, %d messages", err, len(server.Messages()))
			}
		})
	}
}

// A server, or someone in between, that does not offer STARTTLS gets neither the
// password nor the message, though it would take both unencrypted.
func TestStrippedSTARTTLSIsRefused(t *testing.T) {
	server, account := start(t, devsmtp.Options{Plaintext: true})
	err := smtp.Send(context.Background(), account, server.ClientTLS(), "me@example.org", []string{"a@example.org"}, message)
	if !errors.Is(err, mail.ErrOffline) || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("err = %v", err)
	}
	if server.Logins() != 0 || len(server.Messages()) != 0 {
		t.Errorf("%d logins, %d messages", server.Logins(), len(server.Messages()))
	}
}

func TestUntrustedCertificateIsRefused(t *testing.T) {
	for name, implicit := range map[string]bool{"starttls": false, "tls": true} {
		server, account := start(t, devsmtp.Options{TLS: implicit})
		err := smtp.Check(context.Background(), account, nil)
		if !errors.Is(err, mail.ErrOffline) || !strings.Contains(err.Error(), "certificate") || server.Logins() != 0 {
			t.Errorf("%s: err = %v, %d logins", name, err, server.Logins())
		}
	}
}

func TestFailuresAreTyped(t *testing.T) {
	to := []string{"good@example.org", "gone@example.org"}
	refuse := func(code int, enhanced gosmtp.EnhancedCode) func(devsmtp.Message) error {
		return func(devsmtp.Message) error {
			return &gosmtp.SMTPError{Code: code, EnhancedCode: enhanced, Message: "refused: PRIVATE-BODY " + secret}
		}
	}
	for name, c := range map[string]struct {
		options devsmtp.Options
		want    error
		say     string
	}{
		"rejected recipient": {devsmtp.Options{Reject: to[1:]}, mail.ErrRejected, "<gone@example.org>: 550 5.1.1 no such user here"},
		"over the limit":     {devsmtp.Options{MaxBytes: 10}, mail.ErrTooLarge, "takes 10"},
		"too large at DATA":  {devsmtp.Options{Received: refuse(552, gosmtp.EnhancedCode{5, 3, 4})}, mail.ErrTooLarge, "552 5.3.4"},
		"try later":          {devsmtp.Options{Received: refuse(451, gosmtp.EnhancedCode{4, 3, 0})}, mail.ErrOffline, "451"},
		"refused content":    {devsmtp.Options{Received: refuse(554, gosmtp.EnhancedCode{5, 7, 1})}, nil, "554 5.7.1"},
	} {
		t.Run(name, func(t *testing.T) {
			server, account := start(t, c.options)
			err := smtp.Send(context.Background(), account, server.ClientTLS(), "me@example.org", to, message)
			if err == nil || c.want != nil && !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.say) {
				t.Errorf("err = %v, want %v with %q", err, c.want, c.say)
			}
			private(t, err)
			var deferred *smtp.DeferredError
			if errors.As(err, &deferred) != (name == "try later") || deferred != nil && deferred.Said != "451 4.3.0 refused: PRIVATE-BODY [redacted]" {
				t.Errorf("deferred %+v", deferred)
			}
			if len(server.Messages()) != 0 {
				t.Error("something was accepted")
			}
		})
	}
}

func TestWrongPassword(t *testing.T) {
	server, account := start(t, devsmtp.Options{})
	t.Setenv("SMTP_TEST_PW", "wrong-s3cret")
	err := smtp.Check(context.Background(), account, server.ClientTLS())
	if !errors.Is(err, mail.ErrAuth) || strings.Contains(err.Error(), "wrong-s3cret") {
		t.Errorf("err = %v", err)
	}
}

// Ending the context abandons a server that never answers. After the message is
// in, that leaves it unknown whether it was sent.
func TestCancel(t *testing.T) {
	hang := make(chan struct{})
	defer close(hang)
	server, account := start(t, devsmtp.Options{Received: func(devsmtp.Message) error { <-hang; return nil }})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := smtp.Send(ctx, account, server.ClientTLS(), "me@example.org", []string{"a@example.org"}, message)
	if !errors.Is(err, mail.ErrUnconfirmed) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("after DATA: %v", err)
	}
	private(t, err)

	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	account.SMTP.Port = uint16(silent.Addr().(*net.TCPAddr).Port)
	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err = smtp.Check(ctx, account, server.ClientTLS())
	if !errors.Is(err, mail.ErrOffline) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("before the greeting: %v", err)
	}
}

func TestNoSMTPTable(t *testing.T) {
	err := smtp.Check(context.Background(), config.Account{Name: "read-only"}, nil)
	if !errors.Is(err, smtp.ErrNoServer) {
		t.Errorf("err = %v", err)
	}
}

func TestDevServerIsLoopbackOnly(t *testing.T) {
	if s, err := devsmtp.New("0.0.0.0:0", devsmtp.Options{}); err == nil {
		s.Close()
		t.Error("listened on every interface")
	}
}

// What a server says before the connection is encrypted could come from anyone,
// and ends up on a terminal.
func TestServerTextCannotControlTheTerminal(t *testing.T) {
	for name, greeting := range map[string]string{
		"before STARTTLS": "554 \x1b]0;pwned\x07\x1b[31mgo away\r\n",
		"a garbled line":  "\x1b]0;pwned\x07\r\n",
	} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			io.WriteString(conn, greeting)
			io.Copy(io.Discard, conn)
		}()
		_, account := start(t, devsmtp.Options{})
		account.SMTP.Port = uint16(listener.Addr().(*net.TCPAddr).Port)
		err = smtp.Check(context.Background(), account, nil)
		if err == nil || strings.ContainsAny(err.Error(), "\x1b\x07") {
			t.Errorf("%s: err = %q", name, err)
		}
	}
}

// The answer to the message itself can be garbled too, and hold the password.
func TestAGarbledAnswerToTheMessageIsCleaned(t *testing.T) {
	web := httptest.NewTLSServer(nil) // for its certificate
	defer web.Close()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: web.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		io.WriteString(conn, "220 hello\r\n")
		inMessage := false
		for lines := bufio.NewScanner(conn); lines.Scan(); {
			command, _, _ := strings.Cut(lines.Text(), " ")
			switch {
			case inMessage && command == ".":
				io.WriteString(conn, "\x1b]0;pwned\x07 "+secret+"\r\n")
				return
			case inMessage:
			case command == "EHLO":
				io.WriteString(conn, "250-hello\r\n250 AUTH PLAIN\r\n")
			case command == "AUTH":
				io.WriteString(conn, "235 in\r\n")
			case command == "DATA":
				inMessage = true
				io.WriteString(conn, "354 go on\r\n")
			default:
				io.WriteString(conn, "250 fine\r\n")
			}
		}
	}()
	_, account := start(t, devsmtp.Options{TLS: true})
	account.SMTP.Port = uint16(listener.Addr().(*net.TCPAddr).Port)
	roots := x509.NewCertPool()
	roots.AddCert(web.Certificate())
	err = smtp.Send(context.Background(), account, &tls.Config{RootCAs: roots}, "me@example.org", []string{"a@example.org"}, []byte("Subject: hi\r\n\r\nhi\r\n"))
	if !errors.Is(err, mail.ErrUnconfirmed) || strings.ContainsAny(err.Error(), "\x1b\x07") {
		t.Errorf("err = %q", err)
	}
	private(t, err)
}

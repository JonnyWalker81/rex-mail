package imap_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
)

func TestWrongPassword(t *testing.T) {
	s := startServer(t, serverConfig{})
	_, err := connect(t, s, `password.command = ["echo", "wrong-guess"]`).Folders(testContext(t))
	if !errors.Is(err, mail.ErrAuth) || strings.Contains(err.Error(), "wrong-guess") {
		t.Errorf("err = %v, want ErrAuth without the password", err)
	}
}

// parrot refuses every login and quotes the password back.
type parrot struct{ imapserver.SessionIMAP4rev2 }

func (parrot) Login(_, password string) error {
	quoted := strings.ReplaceAll(password, `"`, `\"`)
	return &goimap.Error{Type: goimap.StatusResponseTypeNo, Text: "bad LOGIN " + password + ` or "` + quoted + `"`}
}

func TestServerEchoingThePasswordDoesNotLeakIt(t *testing.T) {
	s := startServer(t, serverConfig{wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
		return parrot{inner}
	}})
	_, err := connect(t, s, `password.command = ["printf", "%s", 'hunter"2']`).Folders(testContext(t))
	if !errors.Is(err, mail.ErrAuth) {
		t.Fatalf("err = %v, want ErrAuth", err)
	}
	if msg := err.Error(); strings.Contains(msg, "hunter") || !strings.Contains(msg, "bad LOGIN") {
		t.Errorf("err = %q", msg)
	}
}

func TestFailingPasswordCommand(t *testing.T) {
	s := startServer(t, serverConfig{})
	_, err := connect(t, s, `password.command = ["sh", "-c", "echo s3cret; exit 1"]`).Folders(testContext(t))
	if !errors.Is(err, mail.ErrAuth) || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("err = %v, want ErrAuth without the output", err)
	}
}

func TestNoServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()
	b := imap.New(account(t, listener.Addr().String()), nil)
	defer b.Close()
	if _, err := b.Folders(testContext(t)); !errors.Is(err, mail.ErrOffline) {
		t.Errorf("err = %v, want ErrOffline", err)
	}
}

func TestReconnectsAfterDrop(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.deliver(t, "INBOX", letter("still here"))
	b := connect(t, s)
	for range 3 {
		got, _, err := b.List(testContext(t), "INBOX", mail.Page{Limit: 10})
		if err != nil || len(got) != 1 {
			t.Fatalf("got %v, err %v", got, err)
		}
		s.hangUp()
	}
}

// stall holds back the first SELECT until released.
type stall struct {
	imapserver.SessionIMAP4rev2
	release <-chan struct{}
}

func (s stall) Select(name string, options *goimap.SelectOptions) (*goimap.SelectData, error) {
	<-s.release
	return s.SessionIMAP4rev2.Select(name, options)
}

func TestContextEndsAStalledCall(t *testing.T) {
	release := make(chan struct{})
	s := startServer(t, serverConfig{wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
		return stall{inner, release}
	}})
	b := connect(t, s)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, _, err := b.List(ctx, "INBOX", mail.Page{Limit: 1})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline", err)
	}
	close(release)
	if _, _, err := b.List(testContext(t), "INBOX", mail.Page{Limit: 1}); err != nil {
		t.Errorf("next call: %v", err)
	}
}

func TestCloseEndsAStalledCall(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	s := startServer(t, serverConfig{wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
		return stall{inner, release}
	}})
	b := connect(t, s)

	result := make(chan error)
	go func() {
		_, _, err := b.List(testContext(t), "INBOX", mail.Page{Limit: 1})
		result <- err
	}()
	time.Sleep(200 * time.Millisecond)
	b.Close()
	select {
	case err := <-result:
		if !errors.Is(err, mail.ErrOffline) {
			t.Errorf("err = %v, want ErrOffline", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close left the call waiting")
	}
	if _, err := b.Folders(testContext(t)); !errors.Is(err, mail.ErrOffline) {
		t.Errorf("after Close: %v, want ErrOffline", err)
	}
}

// selfSigned returns a server certificate for 127.0.0.1 and a client that
// trusts it.
func selfSigned(t *testing.T) (server, client *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}},
		&tls.Config{RootCAs: roots}
}

func TestEncryptedConnections(t *testing.T) {
	serverTLS, clientTLS := selfSigned(t)
	for name, tt := range map[string]struct {
		server   serverConfig
		security string
	}{
		"tls":      {serverConfig{tls: serverTLS}, `imap.security = "tls"`},
		"starttls": {serverConfig{startTLS: serverTLS}, `imap.security = "starttls"`},
	} {
		t.Run(name, func(t *testing.T) {
			s := startServer(t, tt.server)
			a := account(t, s.addr, tt.security)

			trusting := imap.New(a, clientTLS)
			defer trusting.Close()
			if folders, err := trusting.Folders(testContext(t)); err != nil || len(folders) != 1 {
				t.Errorf("folders %v, err %v", folders, err)
			}

			strict := imap.New(a, nil)
			defer strict.Close()
			_, err := strict.Folders(testContext(t))
			if !errors.Is(err, mail.ErrOffline) || !strings.Contains(err.Error(), "certificate") {
				t.Errorf("untrusted certificate: %v", err)
			}
		})
	}
}

func TestCancelledCallKeepsTheConnection(t *testing.T) {
	s := startServer(t, serverConfig{})
	b := connect(t, s)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for range 20 {
		if _, err := b.Folders(testContext(t)); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Folders(cancelled); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want Canceled", err)
		}
	}
	if got := s.connections(); got != 1 {
		t.Errorf("%d connections", got)
	}
}

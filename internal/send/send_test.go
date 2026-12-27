package send_test

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"rex-mail/internal/compose"
	"rex-mail/internal/config"
	"rex-mail/internal/devimap"
	"rex-mail/internal/devsmtp"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
	"rex-mail/internal/send"
)

// Gmail files what is sent through it, so a second copy would show twice.
func TestGmailKeepsItsOwnSentCopy(t *testing.T) {
	store, err := devimap.New("127.0.0.1:0", devimap.Options{
		Folders: []devimap.Folder{{Name: "Sent", Use: goimap.MailboxAttrSent}},
		// The in-memory server cannot say that it is Gmail, so its words are
		// changed on the way out.
		Listener: func(l net.Listener) net.Listener { return gmailListener{l} },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sink, err := devsmtp.New("127.0.0.1:0", devsmtp.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()

	t.Setenv("DEV_PW", devimap.Password)
	_, accounts, err := config.Parse([]byte(`version = 1
[[account]]
name = "g"
email = "` + devimap.Username + `"
password.env = "DEV_PW"
smtp = { host = "127.0.0.1", security = "starttls" }
imap = { host = "127.0.0.1", security = "insecure" }
`))
	if err != nil {
		t.Fatal(err)
	}
	account := accounts[0]
	account.Port = portOf(t, store.Addr())
	account.SMTP.Port = uint16(sink.Port())
	mailbox := imap.New(account, nil)
	defer mailbox.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := compose.New(account.From)
	d.To = []mail.Address{{Email: "a@example.org"}}
	message, err := send.Prepare(ctx, mailbox, account.Name, d, 1<<20, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	folder, err := send.Deliver(ctx, account, mailbox, sink.ClientTLS(), message)
	if err != nil || folder != "" || len(sink.Messages()) != 1 {
		t.Fatalf("folder %q, %v, %d sent", folder, err, len(sink.Messages()))
	}
	if _, total, err := mailbox.List(ctx, "Sent", mail.Page{Limit: 1}); err != nil || total != 0 {
		t.Errorf("%d copies, %v", total, err)
	}
}

// A file over the limit is refused by its size, and one of many too: reading
// either would fill the memory.
func TestTooMuchToAttachIsRefusedUnread(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge")
	chmod := func(mode os.FileMode) {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := compose.New(mail.Address{Email: "me@example.org"})
	d.To = []mail.Address{{Email: "a@example.org"}}
	d.Attachments = []compose.Attachment{{Path: path}, {Path: path}}
	chmod(0)
	for _, size := range []int64{1 << 40, 600 << 10} { // sparse
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
		if _, err := send.Prepare(context.Background(), nil, "", d, 1<<20, time.Now()); err == nil || !strings.Contains(err.Error(), "larger than the 1 MB allowed") {
			t.Errorf("%d bytes: err = %v", size, err)
		}
	}
	chmod(0o600)
	d.Attachments = d.Attachments[:1]
	if _, err := send.Prepare(context.Background(), nil, "", d, 1<<20, time.Now()); err != nil {
		t.Errorf("under the limit: %v", err)
	}
}

func portOf(t *testing.T, addr string) uint16 {
	t.Helper()
	parsed, err := netip.ParseAddrPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Port()
}

type gmailListener struct{ net.Listener }

func (l gmailListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	return gmailConn{conn}, err
}

type gmailConn struct{ net.Conn }

func (c gmailConn) Write(p []byte) (int, error) {
	_, err := c.Conn.Write(bytes.Replace(p, []byte("IMAP4rev1"), []byte("IMAP4rev1 X-GM-EXT-1"), 1))
	return len(p), err
}

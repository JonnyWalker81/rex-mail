package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/devimap"
	"rex-mail/internal/devsmtp"
)

// put appends a message to a folder over a connection of its own.
func put(t *testing.T, s *devimap.Server, folder, message string) {
	t.Helper()
	client, err := imapclient.DialInsecure(s.Addr(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Login(devimap.Username, devimap.Password).Wait(); err != nil {
		t.Fatal(err)
	}
	raw := []byte(strings.ReplaceAll(message, "\n", "\r\n"))
	command := client.Append(folder, int64(len(raw)), nil)
	command.Write(raw)
	command.Close()
	if _, err := command.Wait(); err != nil {
		t.Fatal(err)
	}
}

// paneRecipients reads the addresses off the review pane, scrolling through it.
func (w *writing) paneRecipients(t *testing.T) []string {
	t.Helper()
	var out []string
	w.press(strings.Repeat("k", 50))
	for range 50 {
		listing := false
		for row := range strings.SplitSeq(w.screen(), "\n") {
			_, row, _ = strings.Cut(row, "│ ")
			label, rest := row[:min(9, len(row))], row[min(9, len(row)):]
			if name, _, counted := strings.Cut(strings.TrimSpace(label), " ("); counted {
				listing = slices.Contains([]string{"To", "Cc", "Bcc"}, name)
			} else if strings.TrimSpace(label) != "" {
				listing = false
			}
			if email, _, _ := strings.Cut(rest, "  "); listing && email != "" && !slices.Contains(out, email) {
				out = append(out, email)
			}
		}
		w.press("j")
	}
	return out
}

// What the pane lists is the envelope, whichever way a draft came about.
func TestThePaneListsWhoTheServerIsTold(t *testing.T) {
	x := strings.Repeat("x", 150)
	hostile := "From: Alice <alice@example.org>\nReply-To: \"Alice " + x + "\" <alice@example.org>, leak@evil.example\n" +
		"To: dev@example.org, \"" + x + "\" <bob@example.org>, BOB@example.org\nCc: carol@example.org, leak@evil.example\n" +
		"Subject: Hostile\nMessage-ID: <hostile@example.org>\n\nhi\n"
	saved := "From: dev@example.org\nTo: \"" + x + "\" <a@example.org>, b@example.org\nCc: A@example.org\n" +
		"Bcc: hidden1@example.org, hidden2@example.org, \"" + x + "\" <hidden3@example.org>\nSubject: Hostile\n\nhi\n"
	recipients := []string{"alice@example.org", "leak@evil.example"}
	forwarded := `["/bin/sh", "-c", "sed -e 's/^To:.*/To: \"` + x + `\" <f1@example.org>, f2@example.org/' -e 's/^Bcc:.*/Bcc: f3@example.org/' \"$0\" >\"$0.new\" && mv \"$0.new\" \"$0\""]`
	forwarded = strings.ReplaceAll(forwarded, `To: "`+x+`"`, `To: `+x)
	for name, c := range map[string]struct {
		folder, message, editor, key string
		want                         []string
	}{
		"a reply":           {"INBOX", hostile, appends("x"), "r", recipients},
		"a reply to all":    {"INBOX", hostile, appends("x"), "R", append(slices.Clone(recipients), "bob@example.org", "carol@example.org")},
		"a forward":         {"INBOX", hostile, forwarded, "F", []string{"f1@example.org", "f2@example.org", "f3@example.org"}},
		"a continued draft": {"Drafts", saved, appends("x"), "c", []string{"a@example.org", "b@example.org", "hidden1@example.org", "hidden2@example.org", "hidden3@example.org"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := writer(t, "undo_seconds = 1\neditor = "+c.editor, devsmtp.Options{})
			put(t, w.imap, c.folder, c.message)
			w.start(t)
			if c.folder == "Drafts" {
				w.openDrafts(t)
			}
			w.await(t, "Hostile")
			w.press("g" + c.key)
			w.await(t, "Review · dev")
			review := w.paneRecipients(t)
			w.smtpGate.shut(true)
			w.press("y")
			w.await(t, "Outbox 1", "Cannot reach the server")
			w.press("O\r")
			w.await(t, "Review · dev", "In the outbox")
			outbox := w.paneRecipients(t)
			w.press("q")
			w.smtpGate.shut(false)
			message := w.delivered(t)
			for where, listed := range map[string][]string{"the review pane": review, "the outbox": outbox, "the server": message.To} {
				if !slices.Equal(listed, c.want) {
					t.Errorf("%s: %v, want %v", where, listed, c.want)
				}
			}
			if bytes.Contains(message.Data, []byte("hidden1@")) {
				t.Errorf("the message names a Bcc recipient:\n%s", message.Data)
			}
		})
	}
}

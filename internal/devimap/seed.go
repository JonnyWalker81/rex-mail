package devimap

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

type letter struct {
	folder  string
	from    string
	subject string
	age     time.Duration
	flags   []imap.Flag
	content string // the MIME headers, a blank line and the body
}

// plain is the content of a text message.
func plain(paragraphs ...string) string {
	return "Content-Type: text/plain; charset=utf-8\n\n" + strings.Join(paragraphs, "\n\n") + "\n"
}

// parts is the content of a multipart message.
func parts(kind string, content ...string) string {
	const boundary = "rex-mail-dev"
	var b strings.Builder
	fmt.Fprintf(&b, "MIME-Version: 1.0\nContent-Type: multipart/%s; boundary=%s\n\n", kind, boundary)
	for _, part := range content {
		fmt.Fprintf(&b, "--%s\n%s\n", boundary, part)
	}
	fmt.Fprintf(&b, "--%s--\n", boundary)
	return b.String()
}

func attachment(mediaType, name, data string) string {
	return fmt.Sprintf("Content-Type: %s\nContent-Disposition: attachment; filename=%q\nContent-Transfer-Encoding: base64\n\n%s",
		mediaType, name, base64.StdEncoding.EncodeToString([]byte(data)))
}

// mail is every seeded message, oldest first.
func mail() []letter {
	const hour, day = time.Hour, 24 * time.Hour
	read, flagged := imap.FlagSeen, imap.FlagFlagged

	var letters []letter
	for i := 1; i <= 120; i++ {
		letters = append(letters, letter{
			folder: "Lists", from: "Weekly List <list@example.org>",
			subject: fmt.Sprintf("Issue %d", i), age: time.Duration(121-i) * day, flags: []imap.Flag{read},
			content: plain(fmt.Sprintf("This is issue %d of 120.", i)),
		})
	}

	long := []string{"Everyone,", "Here is the whole report."}
	for i := 1; i <= 30; i++ {
		long = append(long, fmt.Sprintf("Section %d. The numbers for this part of the quarter are in line with what we expected.", i))
	}

	return append(letters,
		letter{folder: "Archive", from: "Alan Turing <alan@example.org>", subject: "Old news", age: 90 * day,
			flags: []imap.Flag{read}, content: plain("Filed long ago.")},
		letter{folder: "Sent", from: "Dev <dev@example.org>", subject: "Re: Lunch on Friday?", age: 2 * hour,
			flags: []imap.Flag{read}, content: plain("Yes, noon works.")},
		letter{folder: "Projects/rex", from: "Ada Lovelace <ada@example.org>", subject: "Block protocol notes", age: 3 * day,
			content: plain("The handshake comes first.")},

		letter{folder: "INBOX", from: "Barbara Liskov <barbara@example.org>", subject: "Welcome to the team", age: 400 * day,
			flags: []imap.Flag{read}, content: plain("Hello,", "Glad to have you.", "Barbara")},
		letter{folder: "INBOX", from: "Offsite Photos <photos@example.org>", subject: "Photos from the offsite", age: 6 * day,
			flags: []imap.Flag{read}, content: "Content-Type: text/html; charset=utf-8\n\n" +
				"<html><head><style>p { color: red }</style></head><body>\n<h1>The offsite</h1>\n" +
				"<p>Forty&nbsp;photos are online &amp; ready.</p>\n<p><a href=\"https://example.com/photos\">See them</a></p>\n</body></html>\n"},
		letter{folder: "INBOX", from: "Edsger Dijkstra <edsger@example.org>", subject: "Quarterly report (long)", age: 3 * day,
			content: plain(append(long, "End of report.")...)},
		letter{folder: "INBOX", from: "Billing <billing@example.org>", subject: "Your invoice for December", age: 2 * day,
			content: parts("mixed",
				"Content-Type: text/plain; charset=utf-8\n\nYour invoice is attached.",
				attachment("application/pdf", "invoice-2026-12.pdf", strings.Repeat("%PDF-1.7 made up\n", 100)),
				attachment("text/csv", "=?utf-8?q?=C3=9Cbersicht.csv?=", "item,price\nhosting,12\n"))},
		letter{folder: "INBOX", from: "=?utf-8?b?SsO8cmdlbiBNw7xsbGVy?= <juergen@example.org>",
			subject: "=?utf-8?q?Gr=C3=BC=C3=9Fe_aus_K=C3=B6ln?=", age: 30 * hour, flags: []imap.Flag{flagged},
			content: "Content-Type: text/plain; charset=iso-8859-1\nContent-Transfer-Encoding: quoted-printable\n\n" +
				"Sch=F6ne Gr=FC=DFe aus K=F6ln!\n"},
		letter{folder: "INBOX", from: "Grace Hopper <grace@example.org>", subject: "Design notes", age: 5 * hour,
			flags: []imap.Flag{read, flagged}, content: parts("alternative",
				"Content-Type: text/plain; charset=utf-8\n\nHi,\n\nI put the design notes here:\nhttps://example.com/rex-mail/design\n\nGrace",
				"Content-Type: text/html; charset=utf-8\n\n<p>Hi,</p><p>The <b>HTML</b> version.</p>")},
		letter{folder: "INBOX", from: "Radia Perlman <radia@example.org>", subject: "=?utf-8?q?Lunch_on_Friday=3F_=F0=9F=8D=9C?=",
			age: 3 * hour, content: plain("Noodles at noon?", "Radia")},
		letter{folder: "INBOX", from: "CI <ci@example.org>", subject: "Build failed on main", age: hour,
			content: plain("The build of main failed in the test step.")},
	)
}

func seed(user *imapmemserver.User) error {
	now := time.Now()
	for i, l := range append(mail(), samples()...) {
		date := now.Add(-l.age)
		raw := fmt.Sprintf("From: %s\nTo: %s\nSubject: %s\nDate: %s\nMessage-ID: <seed-%d@example.org>\n%s",
			l.from, Username, l.subject, date.Format(time.RFC1123Z), i+1, l.content)
		_, err := user.Append(l.folder, bytes.NewReader([]byte(strings.ReplaceAll(raw, "\n", "\r\n"))),
			&imap.AppendOptions{Flags: l.flags, Time: date})
		if err != nil {
			return fmt.Errorf("seed %q: %w", l.folder, err)
		}
	}
	return nil
}

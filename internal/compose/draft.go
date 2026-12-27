// Package compose writes mail: it starts a new message, a reply or a forward,
// turns it into text to edit and back, and builds the message to send. It does
// no I/O.
package compose

import (
	"errors"
	"fmt"
	"regexp"
	"slices"

	"rex-mail/internal/mail"
)

// Draft is a message being written.
type Draft struct {
	From        mail.Address
	To, Cc, Bcc []mail.Address
	Subject     string
	InReplyTo   string   // a message ID with its angle brackets, or ""
	References  []string // message IDs, oldest first
	// Original is the message that the draft answers or forwards, nil for a new
	// one.
	Original *mail.MessageID
	// OriginalAccount names the account that holds Original, and
	// OriginalMessageID is its Message-ID, "" if it has none. A part is taken
	// from no other message.
	OriginalAccount   string
	OriginalMessageID string
	Attachments       []Attachment
	Body              string // lines end in "\n"
}

// Attachment refers to a file to send along: the file at Path, or else part
// number Part, from 1, of the draft's Original.
type Attachment struct {
	Path string
	Part int
	Name string // what the recipient sees; "" takes the file's name
}

// Envelope is whom a message is from and whom it goes to. A recipient is in it
// once, under the first header that names it.
type Envelope struct {
	From        mail.Address
	To, Cc, Bcc []mail.Address
}

// Envelope is what the message is sent with, and what the user is shown.
func (d Draft) Envelope() Envelope {
	seen := map[string]bool{}
	return Envelope{From: d.From, To: others(d.To, nil, seen), Cc: others(d.Cc, nil, seen), Bcc: others(d.Bcc, nil, seen)}
}

// Recipients is the address of everyone the message goes to.
func (e Envelope) Recipients() []string {
	var out []string
	for _, a := range slices.Concat(e.To, e.Cc, e.Bcc) {
		out = append(out, a.Email)
	}
	return out
}

// Validate reports why the draft cannot be sent.
func (d Draft) Validate() error {
	if err := mail.CheckEmail(d.From.Email); err != nil {
		return fmt.Errorf("From: %w", err)
	}
	for _, field := range []struct {
		name string
		list []mail.Address
	}{{"To", d.To}, {"Cc", d.Cc}, {"Bcc", d.Bcc}} {
		for _, a := range field.list {
			if err := mail.CheckEmail(a.Email); err != nil {
				return fmt.Errorf("%s: %w", field.name, err)
			}
		}
	}
	if len(d.Envelope().Recipients()) == 0 {
		return errors.New("no recipient: fill in To, Cc or Bcc")
	}
	for _, id := range append(slices.Clone(d.References), d.InReplyTo) {
		if id != "" && !validID(id) {
			return fmt.Errorf("not a message ID: %q", id)
		}
	}
	for _, a := range d.Attachments {
		switch {
		case a.Path == "" && a.Part < 1:
			return errors.New("an attachment names no file")
		case a.Path == "" && d.Original == nil:
			return fmt.Errorf("attachment %q is part of an original message, and the draft names none", a.Name)
		}
	}
	return nil
}

// messageID is <left@right> in printable ASCII, with no space or second bracket.
var messageID = regexp.MustCompile(`^<[!-;=?A-~]+@[!-;=?A-~]+>$`)

func validID(id string) bool { return len(id) <= 250 && messageID.MatchString(id) }

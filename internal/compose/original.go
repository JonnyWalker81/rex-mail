package compose

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-message"

	"rex-mail/internal/mail"
	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

// Widths of the quoted text view. Plain text keeps its own lines; HTML has to be
// laid out to something.
const (
	plainWidth = 998
	htmlWidth  = 72
	// A thread's References are cut to this many, keeping the first and the
	// latest.
	maxReferences = 20
)

// Original is what a reply or forward takes from the message it answers. Every
// string in it is free of control characters, but for the line breaks of Text.
type Original struct {
	ID                    mail.MessageID
	From, ReplyTo, To, Cc []mail.Address // only addresses that can be sent to
	Subject               string
	Date                  time.Time // zero without a usable Date header
	MessageID             string    // "" if missing or malformed
	References            []string
	Text                  string   // the text view, quoted lines marked with ">"
	Attachments           []string // names, in the order of the parts
	// UnusableSender says that From or Reply-To names someone who cannot be
	// written to, and so is left out above.
	UnusableSender bool
}

var anyID = regexp.MustCompile(`<[^<>\s]*>`)

// ParseOriginal reads the raw message named id.
func ParseOriginal(ctx context.Context, id mail.MessageID, raw []byte) (Original, error) {
	parsed, err := render.Parse(raw)
	if err != nil {
		return Original{}, err
	}
	// A damaged header leaves the threading fields empty.
	var header message.Header
	if entity, _ := message.Read(bytes.NewReader(raw)); entity != nil {
		header = entity.Header
	}
	o := Original{ID: id, Subject: parsed.Subject, Date: parsed.Date, Text: textView(ctx, parsed)}
	o.From, o.To, o.Cc = addresses(header, "From"), addresses(header, "To"), addresses(header, "Cc")
	o.ReplyTo = addresses(header, "Reply-To")
	o.UnusableSender = len(o.From) == 0 || lost(header, "From", o.From) || lost(header, "Reply-To", o.ReplyTo)
	if ids := ids(header, "Message-Id"); len(ids) > 0 {
		o.MessageID = ids[0]
	}
	if o.References = ids(header, "References"); len(o.References) == 0 {
		o.References = ids(header, "In-Reply-To")
	}
	for _, a := range parsed.Attachments {
		o.Attachments = append(o.Attachments, a.Name)
	}
	return o, nil
}

// addresses is the addresses of a header that can be sent to. One bad entry
// does not lose the rest, and a list that cannot be read gives nothing.
func addresses(header message.Header, key string) []mail.Address {
	list, err := mail.ReadAddressHeader(header.Get(key))
	if err != nil {
		return nil
	}
	var out []mail.Address
	for _, a := range list {
		if mail.CheckEmail(a.Email) == nil {
			out = append(out, mail.Address{Name: strings.TrimSpace(term.Clean(a.Name, 0)), Email: a.Email})
		}
	}
	return out
}

// lost reports whether a header names more than the addresses kept of it.
func lost(header message.Header, key string, kept []mail.Address) bool {
	value := strings.TrimSpace(header.Get(key))
	if value == "" {
		return false
	}
	list, err := mail.ReadAddressHeader(value)
	return err != nil || len(list) != len(kept)
}

func ids(header message.Header, key string) []string {
	var out []string
	for _, id := range anyID.FindAllString(header.Get(key), -1) {
		if validID(id) {
			out = append(out, id)
		}
	}
	return out
}

// textView is the message as the reader shows it, with each quote bar written as
// a ">".
func textView(ctx context.Context, m render.Mail) string {
	width := plainWidth
	if m.HTML != "" {
		width = htmlWidth
	}
	var b strings.Builder
	for _, line := range render.Text(ctx, m, render.TextOptions{Width: width}).Lines {
		spans, depth := line.Spans, 0
		for len(spans) > 0 && strings.TrimRight(spans[0].Text, " ") == "│" {
			spans, depth = spans[1:], depth+1
		}
		var text strings.Builder
		for _, span := range spans {
			text.WriteString(span.Text)
		}
		b.WriteString(quoted(depth, text.String()) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// quoted is a line of text behind depth quote marks.
func quoted(depth int, text string) string {
	switch {
	case depth == 0:
		return text
	case text == "":
		return strings.Repeat(">", depth)
	}
	return strings.Repeat(">", depth) + " " + text
}

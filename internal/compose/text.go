package compose

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

// The editable form of a draft is header lines, a blank line and the body:
//
//	From: Me <me@example.org>
//	To: Ada <ada@example.org>
//	Cc:
//	Bcc:
//	Subject: Re: lunch
//	In-Reply-To: <1@example.org>
//	References: <1@example.org>
//	Original: 1700000000.42 INBOX
//	Original-Account: work
//	Original-Message-ID: <1@example.org>
//	Attach: /home/me/menu.pdf
//	Attach-Part: 2 invoice.pdf
//
//	Body.
//
// A header line that starts with a space or a tab continues the one above.
// Original names the message answered or forwarded, as UIDVALIDITY.UID and the
// folder, of the account that Original-Account names, and Attach-Part takes one
// of its attachments along.

// Text is the editable form of d, which ParseText reads back.
func (d Draft) Text() string {
	var b strings.Builder
	line := func(name, value string) {
		// A value never starts a line of its own.
		value = term.Clean(value, 0)
		if value != "" {
			value = " " + value
		}
		b.WriteString(name + ":" + value + "\n")
	}
	line("From", mail.FormatAddress(d.From))
	line("To", formatList(d.To))
	line("Cc", formatList(d.Cc))
	line("Bcc", formatList(d.Bcc))
	line("Subject", d.Subject)
	if d.InReplyTo != "" {
		line("In-Reply-To", d.InReplyTo)
	}
	if len(d.References) > 0 {
		line("References", strings.Join(d.References, " "))
	}
	if o := d.Original; o != nil {
		line("Original", fmt.Sprintf("%d.%d %s", o.UIDValidity, o.UID, o.Folder))
	}
	if d.OriginalAccount != "" {
		line("Original-Account", d.OriginalAccount)
	}
	if d.OriginalMessageID != "" {
		line("Original-Message-ID", d.OriginalMessageID)
	}
	for _, a := range d.Attachments {
		if a.Path != "" {
			line("Attach", a.Path)
		} else {
			line("Attach-Part", strings.TrimSpace(strconv.Itoa(a.Part)+" "+a.Name))
		}
	}
	b.WriteString("\n" + d.Body + "\n")
	return b.String()
}

func formatList(list []mail.Address) string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = mail.FormatAddress(a)
	}
	return strings.Join(out, ", ")
}

// ParseError says what is wrong with the editable form, and where.
type ParseError struct {
	Line int // from 1
	Err  error
}

func (e *ParseError) Error() string { return fmt.Sprintf("line %d: %v", e.Line, e.Err) }
func (e *ParseError) Unwrap() error { return e.Err }

type field struct {
	line        int
	name, value string
}

// ParseText reads the editable form. It checks what each line says; Validate
// checks that the whole can be sent. A file name given with Attach is taken
// as written.
func ParseText(text string) (Draft, error) {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	fail := func(line int, format string, args ...any) (Draft, error) {
		return Draft{}, &ParseError{line, fmt.Errorf(format, args...)}
	}
	for i, l := range lines {
		if !utf8.ValidString(l) {
			return fail(i+1, "not UTF-8")
		}
	}

	var fields []field
	body := -1
	for i, l := range lines {
		if l == "" {
			body = i + 1
			break
		}
		if strings.ContainsFunc(l, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) {
			return fail(i+1, "a control character in a header")
		}
		if l[0] == ' ' || l[0] == '\t' {
			if len(fields) == 0 {
				return fail(i+1, "continues no header")
			}
			fields[len(fields)-1].value += " " + strings.TrimSpace(l)
			continue
		}
		name, value, ok := strings.Cut(l, ":")
		if !ok {
			return fail(i+1, "not a header such as \"To: ada@example.org\". A blank line starts the body")
		}
		fields = append(fields, field{i + 1, name, strings.TrimSpace(value)})
	}
	if body < 0 {
		return fail(len(lines), "no blank line after the headers")
	}

	d := Draft{Body: strings.Join(lines[body:], "\n")}
	seen := map[string]bool{}
	for _, f := range fields {
		name := strings.ToLower(f.name)
		if seen[name] && name != "attach" && name != "attach-part" {
			return fail(f.line, "%s is given twice", f.name)
		}
		seen[name] = true
		var err error
		switch name {
		case "from":
			var from []mail.Address
			if from, err = mail.ParseAddresses(f.value); err == nil && len(from) != 1 {
				err = errors.New("wants one address")
			}
			if err == nil {
				d.From = from[0]
			}
		case "to":
			d.To, err = mail.ParseAddresses(f.value)
		case "cc":
			d.Cc, err = mail.ParseAddresses(f.value)
		case "bcc":
			d.Bcc, err = mail.ParseAddresses(f.value)
		case "subject":
			d.Subject = f.value
		case "in-reply-to":
			if f.value != "" && !validID(f.value) {
				err = errors.New("wants one message ID, such as <id@example.org>")
			}
			d.InReplyTo = f.value
		case "references":
			d.References = strings.Fields(f.value)
			if slices.ContainsFunc(d.References, func(id string) bool { return !validID(id) }) {
				err = errors.New("wants message IDs, such as <id@example.org>, with spaces between")
			}
			if len(d.References) == 0 {
				d.References = nil
			}
		case "original":
			d.Original, err = parseOriginalID(f.value)
		case "original-account":
			d.OriginalAccount = f.value
		case "original-message-id":
			if f.value != "" && !validID(f.value) {
				err = errors.New("wants one message ID, such as <id@example.org>")
			}
			d.OriginalMessageID = f.value
		case "attach":
			if f.value == "" {
				err = errors.New("wants a file name")
			}
			d.Attachments = append(d.Attachments, Attachment{Path: f.value})
		case "attach-part":
			number, filename, _ := strings.Cut(f.value, " ")
			part, convErr := strconv.Atoi(number)
			if convErr != nil || part < 1 {
				err = errors.New("wants the number of the part, and its name")
			}
			d.Attachments = append(d.Attachments, Attachment{Part: part, Name: strings.TrimSpace(filename)})
		default:
			err = errors.New("unknown header")
		}
		if err != nil {
			return fail(f.line, "%s: %w", f.name, err)
		}
	}
	if !seen["from"] {
		return fail(1, "no From header")
	}
	return d, nil
}

func parseOriginalID(value string) (*mail.MessageID, error) {
	numbers, folder, ok := strings.Cut(value, " ")
	validity, uid, dot := strings.Cut(numbers, ".")
	v, errV := strconv.ParseUint(validity, 10, 32)
	u, errU := strconv.ParseUint(uid, 10, 32)
	if !ok || !dot || errV != nil || errU != nil || folder == "" {
		return nil, errors.New("wants UIDVALIDITY.UID FOLDER")
	}
	return &mail.MessageID{Folder: folder, UIDValidity: uint32(v), UID: uint32(u)}, nil
}

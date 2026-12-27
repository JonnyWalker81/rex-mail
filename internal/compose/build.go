package compose

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

const (
	flowWidth = 72  // where a paragraph is broken
	maxLine   = 998 // the longest line a message may hold, RFC 5322
)

// Stamp is what tells one sending of a draft from another.
type Stamp struct {
	MessageID string
	Date      time.Time
}

// NewStamp makes a message ID at the sender's domain.
func NewStamp(from mail.Address, now time.Time) Stamp {
	_, domain, _ := strings.Cut(from.Email, "@")
	return Stamp{MessageID: "<" + strings.ToLower(rand.Text()) + "@" + domain + ">", Date: now}
}

// File is the content of an attachment.
type File struct {
	Name string
	Type string // the MIME type, "" if unknown
	Data []byte
}

// Build is the RFC 5322 message to send and to file as sent. It names no Bcc
// recipient: those are only in Recipients. files holds the content of the
// draft's attachments, in their order.
func Build(d Draft, stamp Stamp, files []File) ([]byte, error) {
	d.Bcc = nil
	return build(d, stamp, files)
}

// BuildDraft is the message to keep among the drafts, Bcc and all.
func BuildDraft(d Draft, stamp Stamp, files []File) ([]byte, error) {
	return build(d, stamp, files)
}

func build(d Draft, stamp Stamp, files []File) ([]byte, error) {
	if len(files) != len(d.Attachments) {
		return nil, fmt.Errorf("%d attachments, and the content of %d", len(d.Attachments), len(files))
	}
	if err := mail.CheckEmail(d.From.Email); err != nil {
		return nil, fmt.Errorf("From: %w", err)
	}
	var b bytes.Buffer
	header := func(name, value string) {
		if value != "" {
			b.WriteString(fold(name+": "+value) + "\r\n")
		}
	}
	header("Date", stamp.Date.Format("Mon, 02 Jan 2006 15:04:05 -0700"))
	header("From", addressHeader([]mail.Address{d.From}))
	header("To", addressHeader(d.To))
	header("Cc", addressHeader(d.Cc))
	header("Bcc", addressHeader(d.Bcc))
	header("Subject", encodeText(term.Clean(d.Subject, 0)))
	header("Message-ID", stamp.MessageID)
	// An ID that is not one is left out rather than copied into a header.
	if validID(d.InReplyTo) {
		header("In-Reply-To", d.InReplyTo)
	}
	var references []string
	for _, id := range d.References {
		if validID(id) {
			references = append(references, id)
		}
	}
	header("References", strings.Join(references, " "))
	header("MIME-Version", "1.0")

	text, encoding := textBody(d.Body)
	const textType = "text/plain; charset=utf-8; format=flowed"
	if len(files) == 0 {
		header("Content-Type", textType)
		header("Content-Transfer-Encoding", encoding)
		b.WriteString("\r\n")
		b.Write(text)
		return b.Bytes(), nil
	}

	parts := multipart.NewWriter(&b)
	header("Content-Type", "multipart/mixed; boundary="+parts.Boundary())
	b.WriteString("\r\n")
	add := func(h textproto.MIMEHeader, content []byte) error {
		w, err := parts.CreatePart(h)
		if err == nil {
			_, err = w.Write(content)
		}
		return err
	}
	if err := add(textproto.MIMEHeader{"Content-Type": {textType}, "Content-Transfer-Encoding": {encoding}}, text); err != nil {
		return nil, err
	}
	for _, f := range files {
		if err := add(attachmentHeader(f), base64Lines(f.Data)); err != nil {
			return nil, err
		}
	}
	if err := parts.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// addressHeader encodes names that are not plain ASCII and quotes those that
// need it.
func addressHeader(list []mail.Address) string {
	out := make([]string, len(list))
	for i, a := range list {
		if mail.CheckEmail(a.Email) != nil {
			continue // Validate has refused it
		}
		// Capped, for a name without spaces cannot be folded.
		out[i] = (&netmail.Address{Name: capped(term.Clean(a.Name, 0)), Address: a.Email}).String()
	}
	return strings.Join(out, ", ")
}

// capped is a name cut to what a header line has room for, encoded or not.
func capped(name string) string {
	for len(name) > 200 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

// encodeText is s as the value of an unstructured header: as it is if that says
// the same, and in encoded words (RFC 2047) if not.
func encodeText(s string) string {
	plain := !strings.Contains(s, "=?") && !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII })
	for word := range strings.SplitSeq(s, " ") {
		plain = plain && len(word) <= flowWidth
	}
	if plain {
		return s
	}
	var words []string
	for s != "" {
		n := min(len(s), 45)
		for n < len(s) && !utf8.RuneStart(s[n]) {
			n--
		}
		words = append(words, "=?utf-8?b?"+base64.StdEncoding.EncodeToString([]byte(s[:n]))+"?=")
		s = s[n:]
	}
	return strings.Join(words, " ")
}

// fold breaks a header line at spaces so that it stays short.
func fold(line string) string {
	var b strings.Builder
	length := 0
	for i, word := range strings.Split(line, " ") {
		switch {
		case i == 0:
		case word != "" && length+1+len(word) > 76:
			b.WriteString("\r\n ")
			length = 1
		default:
			b.WriteString(" ")
			length++
		}
		b.WriteString(word)
		length += len(word)
	}
	return b.String()
}

// textBody is the body as format=flowed text (RFC 3676), and its transfer
// encoding.
func textBody(body string) ([]byte, string) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ToValidUTF8(strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, body), "\uFFFD")

	var lines []string
	for line := range strings.SplitSeq(strings.TrimRight(body, "\n"), "\n") {
		lines = append(lines, flow(line)...)
	}
	text := strings.Join(lines, "\n") + "\n"

	sevenBit := !strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII })
	for _, l := range lines {
		sevenBit = sevenBit && len(l) <= maxLine
	}
	if sevenBit {
		return []byte(strings.ReplaceAll(text, "\n", "\r\n")), "7bit"
	}
	var b bytes.Buffer
	w := quotedprintable.NewWriter(&b)
	w.Write([]byte(text)) // a bytes.Buffer does not fail
	w.Close()
	return b.Bytes(), "quoted-printable"
}

// flow turns one line as written into the lines that carry it. All but the last
// end in a space, which tells the reader to join them again.
func flow(line string) []string {
	if line == "-- " { // the signature mark keeps its space
		return []string{line}
	}
	depth := 0
	for strings.HasPrefix(line, ">") {
		depth++
		line = line[1:]
		if strings.HasPrefix(line, " >") {
			line = line[1:]
		}
	}
	if depth > 0 {
		line = strings.TrimPrefix(line, " ")
	}
	line = strings.TrimRight(line, " ")

	var out []string
	emit := func(segment string) {
		switch {
		case depth > 0:
			segment = quoted(depth, segment)
		// Space-stuffing: the reader takes one space off.
		case strings.HasPrefix(segment, " ") || strings.HasPrefix(segment, ">") || strings.HasPrefix(segment, "From "):
			segment = " " + segment
		}
		out = append(out, segment)
	}
	for utf8.RuneCountInString(line) > flowWidth {
		// Break after the last run of spaces that fits, or else the first one.
		cut, runes := 0, 0
		for i := 1; i < len(line); i++ {
			if utf8.RuneStart(line[i]) {
				runes++
			}
			// A line of just "-- " would mark the start of the signature.
			if line[i-1] == ' ' && line[i] != ' ' && line[:i] != "-- " {
				if runes > flowWidth && cut > 0 {
					break
				}
				cut = i
				if runes >= flowWidth {
					break
				}
			}
		}
		if cut == 0 {
			break // one long word
		}
		emit(line[:cut])
		line = line[cut:]
	}
	emit(line)
	return out
}

func attachmentHeader(f File) textproto.MIMEHeader {
	name := capped(term.Clean(f.Name, 0))
	if name == "" {
		name = "attachment"
	}
	kind, _, err := mime.ParseMediaType(f.Type)
	// An attached message or multipart may not be sent in base64 as what it is.
	if err != nil || !strings.Contains(kind, "/") || strings.HasPrefix(kind, "message/") || strings.HasPrefix(kind, "multipart/") {
		kind = "application/octet-stream"
	}
	params := map[string]string{"name": name}
	if strings.HasPrefix(kind, "text/") && utf8.Valid(f.Data) {
		params["charset"] = "utf-8"
	}
	contentType := mime.FormatMediaType(kind, params)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return textproto.MIMEHeader{
		"Content-Type":              {contentType},
		"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": name})},
		"Content-Transfer-Encoding": {"base64"},
	}
}

func base64Lines(data []byte) []byte {
	encoded := base64.StdEncoding.EncodeToString(data)
	var b bytes.Buffer
	for len(encoded) > 76 {
		b.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	b.WriteString(encoded + "\r\n")
	return b.Bytes()
}

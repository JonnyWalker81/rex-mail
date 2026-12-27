// Package render turns a raw message into something to read: styled lines for a
// grid of terminal cells, or a picture of its HTML.
package render

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/charset"
	gomail "github.com/emersion/go-message/mail"
	"golang.org/x/text/encoding/charmap"

	"rex-mail/internal/mail"

	"rex-mail/internal/term"
)

// Limits on what a message can make the parser do.
const (
	maxDepth = 20
	maxParts = 500
)

// Mail is a parsed message. The strings that describe it are safe to show. The
// bodies are as the sender wrote them, in UTF-8; show them through Text.
type Mail struct {
	Subject      string
	From, To, Cc []mail.Address
	Date         time.Time // zero without a usable Date header

	Plain string
	HTML  string

	Inline      map[string][]byte // parts that the HTML refers to, by Content-ID
	Attachments []Attachment
	Notices     []string // what could not be read

	flowed, delSp bool // Plain is format=flowed

	files [][]byte // the content of Attachments, in their order
}

// AttachmentData is the content of Attachments[i], decoded. Text in a known
// character set comes as UTF-8.
func (m Mail) AttachmentData(i int) []byte { return m.files[i] }

// Attachment is a part to save, not to show.
type Attachment struct {
	Name string
	Type string // the MIME type
	Size int    // decoded bytes
}

// Parse reads an RFC 5322 message. A damaged message gives what could be read
// and a notice; only an empty one is an error.
func Parse(raw []byte) (Mail, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return Mail{}, errors.New("empty message")
	}
	entity, err := message.Read(bytes.NewReader(raw))
	if entity == nil {
		return Mail{Plain: toUTF8(raw), Notices: []string{"the message header is damaged"}}, nil
	}
	p := &parser{}
	p.decodeFailed(err)
	p.header(entity.Header)
	b := p.walk(entity, 0)
	p.mail.Plain, p.mail.HTML, p.mail.flowed, p.mail.delSp = b.plain, b.html, b.flowed, b.delSp
	p.placeInline()

	if m := p.mail; m.Plain == "" && m.HTML == "" && len(m.Attachments) == 0 && len(m.Notices) > 0 {
		_, body, _ := bytes.Cut(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), []byte("\n\n"))
		p.mail.Plain = toUTF8(body)
	}
	return p.mail, nil
}

type parser struct {
	mail    Mail
	parts   int
	related []relatedPart // parts with a Content-ID, until the HTML is known
}

type relatedPart struct {
	id   string
	data []byte
	Attachment
}

// bodies is the text of one part and everything below it.
type bodies struct {
	plain, html   string
	flowed, delSp bool
}

func (p *parser) notice(text string) {
	if !slices.Contains(p.mail.Notices, text) {
		p.mail.Notices = append(p.mail.Notices, text)
	}
}

// decodeFailed notes an error that left an entity readable but not decoded.
func (p *parser) decodeFailed(err error) {
	switch {
	case message.IsUnknownCharset(err):
		p.notice("some text is in an unknown character set")
	case message.IsUnknownEncoding(err):
		p.notice("a part has an unknown transfer encoding")
	}
}

func (p *parser) header(h message.Header) {
	p.mail.Subject = term.Clean(headerText(h.Get("Subject")), 0)
	p.mail.From = addresses(h, "From")
	p.mail.To = addresses(h, "To")
	p.mail.Cc = addresses(h, "Cc")
	p.mail.Date, _ = (&gomail.Header{Header: h}).Date()
}

func addresses(h message.Header, key string) []mail.Address {
	list, err := (&gomail.Header{Header: h}).AddressList(key)
	if err != nil {
		return []mail.Address{{Name: term.Clean(headerText(h.Get(key)), 0)}}
	}
	var out []mail.Address
	for _, a := range list {
		out = append(out, mail.Address{Name: term.Clean(a.Name, 0), Email: term.Clean(a.Address, 0)})
	}
	return out
}

// headerText decodes encoded words, leaving what it cannot decode.
func headerText(value string) string {
	decoded, err := (&mime.WordDecoder{CharsetReader: charset.Reader}).DecodeHeader(value)
	if err != nil {
		decoded = value
	}
	return toUTF8([]byte(decoded))
}

// toUTF8 reads bytes that claim no character set the way mail clients do: as
// UTF-8 if they are that, and as Windows-1252 if not.
func toUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	decoded, err := charmap.Windows1252.NewDecoder().Bytes(b)
	if err != nil {
		return strings.ToValidUTF8(string(b), "\uFFFD")
	}
	return string(decoded)
}

func (p *parser) walk(e *message.Entity, depth int) bodies {
	p.parts++
	if depth > maxDepth || p.parts > maxParts {
		p.notice("the message has too many parts to read them all")
		return bodies{}
	}
	mr := e.MultipartReader()
	if mr == nil {
		return p.leaf(e)
	}

	var children []bodies
	for {
		child, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if child == nil {
			p.notice("the message is cut off or damaged")
			break
		}
		p.decodeFailed(err)
		children = append(children, p.walk(child, depth+1))
	}

	if mediaType, _, _ := e.Header.ContentType(); mediaType == "multipart/alternative" {
		return preferred(children)
	}
	return joined(children)
}

// preferred picks one body of each kind from the alternatives. Later ones are
// preferred.
func preferred(alternatives []bodies) bodies {
	var out bodies
	for _, b := range alternatives {
		if b.plain != "" {
			out.plain, out.flowed, out.delSp = b.plain, b.flowed, b.delSp
		}
		if b.html != "" {
			out.html = b.html
		}
	}
	return out
}

// joined puts the bodies of parts that follow each other into one.
func joined(parts []bodies) bodies {
	var out bodies
	anyHTML := slices.ContainsFunc(parts, func(b bodies) bool { return b.html != "" })
	for _, b := range parts {
		if b.plain != "" {
			if out.plain == "" {
				out.flowed, out.delSp = b.flowed, b.delSp
			} else {
				out.plain = strings.TrimSuffix(out.plain, "\n") + "\n\n"
			}
			out.plain += b.plain
		}
		switch {
		case b.html != "":
			out.html += b.html
		case anyHTML && b.plain != "": // a list's footer under an HTML message
			out.html += `<pre style="white-space:pre-wrap">` + html.EscapeString(b.plain) + "</pre>"
		}
	}
	return out
}

func (p *parser) leaf(e *message.Entity) bodies {
	mediaType, params, _ := e.Header.ContentType()
	if mediaType == "" {
		mediaType = "text/plain"
	}
	disposition, dispositionParams, _ := e.Header.ContentDisposition()
	name := dispositionParams["filename"]
	if name == "" {
		name = params["name"]
	}
	name = term.Clean(name, 0)

	data, err := io.ReadAll(e.Body)
	if err != nil {
		p.notice("the message is cut off or damaged")
	}

	isText := mediaType == "text/plain" || mediaType == "text/html"
	if isText && disposition != "attachment" && (name == "" || disposition == "inline") {
		text := strings.ReplaceAll(toUTF8(data), "\r\n", "\n")
		if mediaType == "text/html" {
			return bodies{html: text}
		}
		return bodies{
			plain:  text,
			flowed: strings.EqualFold(params["format"], "flowed"),
			delSp:  strings.EqualFold(params["delsp"], "yes"),
		}
	}

	if name == "" {
		name = fmt.Sprintf("part-%d", p.parts)
		if ext, _ := mime.ExtensionsByType(mediaType); len(ext) > 0 {
			name += ext[0]
		}
	}
	a := Attachment{Name: name, Type: term.Clean(mediaType, 0), Size: len(data)}
	if id := strings.Trim(e.Header.Get("Content-Id"), "<> "); id != "" {
		p.related = append(p.related, relatedPart{id: id, data: data, Attachment: a})
		if disposition != "attachment" {
			return bodies{}
		}
	}
	p.attach(a, data)
	return bodies{}
}

func (p *parser) attach(a Attachment, data []byte) {
	p.mail.Attachments = append(p.mail.Attachments, a)
	p.mail.files = append(p.mail.files, data)
}

// placeInline files each part with a Content-ID: under Inline for the HTML to
// use, and as an attachment if the HTML does not mention it.
func (p *parser) placeInline() {
	for _, part := range p.related {
		if p.mail.Inline == nil {
			p.mail.Inline = map[string][]byte{}
		}
		p.mail.Inline[part.id] = part.data
		referred := strings.Contains(p.mail.HTML, "cid:"+part.id)
		if !referred && !slices.Contains(p.mail.Attachments, part.Attachment) {
			p.attach(part.Attachment, part.data)
		}
	}
}

package render

import (
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// maxPage is the size of the largest page that the browser is given.
const maxPage = 64 << 20

// ErrPageTooLarge means that the message, with the parts that it shows put in
// place, is too large to draw.
var ErrPageTooLarge = errors.New("the message is too large to draw")

var (
	// addressAttributes hold an address that is loaded.
	addressAttributes = []string{"src", "background", "poster"}
	// cssReference matches a url() of CSS that names a part of the message.
	cssReference = regexp.MustCompile(`(?i)(url\(\s*["']?)(cid:[^"'\s()<>]+)`)
)

// filler writes the parts of a message into its HTML, as data URLs, where the
// HTML loads them by cid:. A part can be referred to any number of times, so it
// counts what the page will take before building any of it.
type filler struct {
	inline map[string][]byte
	urls   map[string]string // data URLs made so far, by Content-ID
	out    strings.Builder
	// The size of the page, escaped, as far as it is written, and that of the
	// data URLs waiting to be.
	size, waiting int
	tooLarge      bool
}

// fill returns mailHTML with its parts in place.
func fill(mailHTML string, inline map[string][]byte) (string, error) {
	if len(mailHTML) > maxPage {
		return "", ErrPageTooLarge
	}
	f := &filler{inline: inline, urls: map[string]string{}}
	tokens := html.NewTokenizer(strings.NewReader(mailHTML))
	inStyle := false
	for !f.tooLarge {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			return f.out.String(), nil
		}
		piece := string(tokens.Raw()) // reading the token changes it
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			inStyle = token.DataAtom == atom.Style
			if f.fillTag(&token) {
				piece = token.String()
			}
		case html.TextToken:
			if inStyle {
				piece = f.fillCSS(piece)
			}
		default:
			inStyle = false
		}
		f.write(piece)
	}
	return "", ErrPageTooLarge
}

// write adds a piece of the page, whose data URLs are those waiting.
func (f *filler) write(piece string) {
	// The page goes into an attribute, where these grow. A data URL has none.
	escaped := len(piece)
	for _, c := range []byte(piece) {
		switch c {
		case '&', '\'', '"':
			escaped += 4
		case '<', '>':
			escaped += 3
		}
	}
	f.size, f.waiting = f.size+escaped, 0
	if f.size > maxPage {
		f.tooLarge = true
		return
	}
	f.out.WriteString(piece)
}

// fillTag puts parts into a tag's attributes, and reports whether it did.
func (f *filler) fillTag(token *html.Token) bool {
	filled := false
	for i, a := range token.Attr {
		value := a.Val
		switch {
		case slices.Contains(addressAttributes, a.Key):
			if data, ok := f.dataURL(strings.TrimSpace(a.Val)); ok {
				value = data
			}
		case a.Key == "style":
			value = f.fillCSS(a.Val)
		}
		filled = filled || value != a.Val
		token.Attr[i].Val = value
	}
	return filled
}

func (f *filler) fillCSS(css string) string {
	return cssReference.ReplaceAllStringFunc(css, func(match string) string {
		m := cssReference.FindStringSubmatch(match)
		if data, ok := f.dataURL(m[2]); ok {
			return m[1] + data
		}
		return match
	})
}

// dataURL is the part that address names, if it is a cid: address of one and
// the page has room for it.
func (f *filler) dataURL(address string) (string, bool) {
	const scheme = "cid:"
	if len(address) < len(scheme) || !strings.EqualFold(address[:len(scheme)], scheme) {
		return "", false
	}
	id := address[len(scheme):]
	part, ok := f.inline[id]
	if unescaped, err := url.PathUnescape(id); !ok && err == nil {
		id = unescaped
		part, ok = f.inline[id]
	}
	if !ok {
		return "", false
	}
	made := f.urls[id]
	length := len(made)
	if made == "" {
		length = base64.StdEncoding.EncodedLen(len(part))
	}
	if f.tooLarge || f.size+f.waiting+length > maxPage {
		f.tooLarge = true
		return "", false
	}
	f.waiting += length
	if made == "" {
		made = "data:" + contentType(part) + ";base64," + base64.StdEncoding.EncodeToString(part)
		f.urls[id] = made
	}
	return made, true
}

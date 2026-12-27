package render

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"rex-mail/internal/term"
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
	// These match an attribute that names an address on the web, a srcset, which
	// lists some, and CSS that loads one.
	webAddress = regexp.MustCompile(`(?i)^\s*(https?:)?[/\\]{2}`)
	webSet     = regexp.MustCompile(`(?i)(^|[\s,])(https?:)?[/\\]{2}`)
	webCSS     = regexp.MustCompile(`(?i)(url\(|@import)\s*["']?\s*(https?:)?//`)
)

// loadsFromWeb reports whether the picture of a message would show something
// from the web.
func loadsFromWeb(mailHTML string) bool {
	tokens := html.NewTokenizer(strings.NewReader(mailHTML))
	inStyle := false
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			inStyle = token.DataAtom == atom.Style
			if slices.ContainsFunc(token.Attr, func(a html.Attribute) bool {
				return onWeb(a) || a.Key == "style" && webCSS.MatchString(a.Val) ||
					a.Key == "href" && token.DataAtom == atom.Link && webAddress.MatchString(a.Val)
			}) {
				return true
			}
		case html.TextToken:
			if inStyle && webCSS.Match(tokens.Raw()) {
				return true
			}
		default:
			inStyle = false
		}
	}
}

// onWeb reports whether a is the address of an image, or of some, on the web.
func onWeb(a html.Attribute) bool {
	if a.Key == "srcset" {
		return webSet.MatchString(a.Val)
	}
	return slices.Contains(addressAttributes, a.Key) && webAddress.MatchString(a.Val)
}

// filler writes the parts of a message into its HTML, as data URLs, where the
// HTML loads them by cid:. A part can be referred to any number of times, so it
// counts what the page will take before building any of it.
type filler struct {
	inline map[string][]byte
	remote bool              // images on the web may load
	urls   map[string]string // data URLs made so far, by Content-ID
	out    strings.Builder
	// The size of the page, escaped, as far as it is written, and that of the
	// data URLs waiting to be.
	size, waiting int
	tooLarge      bool
}

// fill returns mailHTML with its parts in place, and unless remote is set, with
// a grey box for each image on the web.
func fill(mailHTML string, inline map[string][]byte, remote bool) (string, error) {
	if len(mailHTML) > maxPage {
		return "", ErrPageTooLarge
	}
	f := &filler{inline: inline, remote: remote, urls: map[string]string{}}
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
	filled := !f.remote && (token.DataAtom == atom.Img || token.DataAtom == atom.Source) && greyOut(token)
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

// greyOut puts a grey box in place of an image that is on the web, for a browser
// marks one that it may not load as broken. It reports whether it did.
func greyOut(token *html.Token) bool {
	if !slices.ContainsFunc(token.Attr, onWeb) {
		return false
	}
	alt, width, height := "", 0, 0
	for _, a := range token.Attr {
		switch a.Key {
		case "alt":
			alt = term.Truncate(term.Clean(a.Val, 0), maxAltWidth)
		case "width":
			if n, ok := pixels("", a.Val); ok {
				width = max(n, 1)
			}
		case "height":
			if n, ok := pixels("", a.Val); ok {
				height = max(n, 1)
			}
		}
	}
	token.Attr = slices.DeleteFunc(token.Attr, func(a html.Attribute) bool { return a.Key == "src" || a.Key == "srcset" })
	if token.DataAtom == atom.Img {
		token.Attr = append(token.Attr, html.Attribute{Key: "src", Val: greyBox(alt, width, height)})
	}
	return true
}

// greyBox is the data URL of a box with words in it. A width or height of 0 is
// not known.
func greyBox(words string, width, height int) string {
	if height == 0 {
		height = 24
	}
	if width == 0 {
		width = 24 + 7*utf8.RuneCountInString(words)
	}
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d"><rect width="100%%" height="100%%" fill="#dcdcdc"/>`+
		`<text x="50%%" y="50%%" text-anchor="middle" dominant-baseline="central" font-family="sans-serif" font-size="12" fill="#555">%s</text></svg>`,
		width, height, html.EscapeString(words))
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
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

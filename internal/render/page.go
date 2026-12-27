package render

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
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
	// setCarried matches what of a srcset is not an address on the web.
	setCarried = regexp.MustCompile(`(?i)(^|[\s,])(data:\S*|cid:[^\s,]*|[\d.]+[wxh])`)
	cssEscape  = regexp.MustCompile(`\\(?:([0-9a-fA-F]{1,6})\s?|([^\n]))`)
	cssLoads   = regexp.MustCompile(`(?i)@import|image-set\(|url\(\s*["']?\s*([^\s"')]{0,5})`)
)

// maxCSS is the size of the longest style that is searched for addresses.
const maxCSS = 1 << 20

// loadsFromWeb reports whether the picture of a message could show something
// that the message does not carry. It does not read a page as a browser does, so
// where the two may differ it says yes.
func loadsFromWeb(ctx context.Context, mailHTML string) bool {
	tokens := html.NewTokenizer(strings.NewReader(mailHTML))
	var within atom.Atom // the element whose text is not HTML to the tokenizer
	for ctx.Err() == nil {
		switch tokens.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			within = 0
			switch token.DataAtom {
			case atom.Base, atom.Svg, atom.Math, atom.Iframe, atom.Object, atom.Link:
				return true
			case atom.Style, atom.Title, atom.Textarea, atom.Xmp, atom.Noembed, atom.Noframes, atom.Noscript, atom.Plaintext:
				within = token.DataAtom
			}
			if slices.ContainsFunc(token.Attr, func(a html.Attribute) bool { return onWeb(a) || a.Key == "style" && cssOnWeb(a.Val) }) {
				return true
			}
		case html.TextToken:
			if within == 0 {
				break
			}
			// A browser may take the text for HTML. Styles are often in a comment.
			text := string(tokens.Raw())
			if strings.Contains(strings.ReplaceAll(text, "<!--", ""), "<") || within == atom.Style && cssOnWeb(text) {
				return true
			}
		default:
			within = 0
		}
	}
	return false
}

// onWeb reports whether a is the address of an image, or of some, that the
// message does not carry.
func onWeb(a html.Attribute) bool {
	if a.Key == "srcset" {
		return strings.Trim(setCarried.ReplaceAllString(a.Val, ""), ", \t\r\n\f") != ""
	}
	return slices.Contains(addressAttributes, a.Key) && !carried(a.Val)
}

// carried reports whether an address needs nothing but the message.
func carried(address string) bool {
	address = strings.TrimLeftFunc(address, func(r rune) bool { return r <= ' ' })
	return address == "" || address[0] == '#' || hasScheme(address, "data:") || hasScheme(address, "cid:")
}

func hasScheme(address, scheme string) bool {
	return len(address) >= len(scheme) && strings.EqualFold(address[:len(scheme)], scheme)
}

func cssOnWeb(css string) bool {
	if len(css) > maxCSS {
		return true
	}
	loads := func(css string) bool {
		return slices.ContainsFunc(cssLoads.FindAllStringSubmatch(css, -1), func(m []string) bool {
			return !hasScheme(m[0], "url(") || !carried(m[1])
		})
	}
	if loads(css) {
		return true
	}
	return strings.Contains(css, `\`) && loads(cssEscape.ReplaceAllStringFunc(css, func(match string) string {
		code, err := strconv.ParseUint(strings.TrimSpace(match[1:]), 16, 32)
		if err != nil {
			return match[1:]
		}
		return string(rune(code))
	}))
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

// greyBoxes is the style of images that greyOut has been at. The message's own
// styles decide on their size and on whether they show. Words that do not fit
// would leave a gap below.
const greyBoxes = `<style>:where(img:not([src],[hidden])){display:inline-block;overflow:hidden}` +
	`img:not([src]){background-color:#dcdcdc!important;color:#555!important}</style>`

// greyOut takes the address from an image that is on the web, for a browser marks
// one that it may not load as broken. Without an address it lays out the words
// for the image in the same way, and without words it leaves out the mark. It reports whether it
// did.
func greyOut(token *html.Token) bool {
	if !slices.ContainsFunc(token.Attr, onWeb) {
		return false
	}
	token.Attr = slices.DeleteFunc(token.Attr, func(a html.Attribute) bool {
		return onWeb(a) || a.Key == "src" && strings.TrimSpace(a.Val) == ""
	})
	return true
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
	if !hasScheme(address, scheme) {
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

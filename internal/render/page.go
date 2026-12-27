package render

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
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
	// These match what an address in a tag or in CSS may be written with, and what
	// of a srcset is not an address on the web.
	addressNoise = strings.NewReplacer("\t", "", "\n", "", "\r", "")
	setCarried   = regexp.MustCompile(`(?i)(^|[\s,])(data:\S*|cid:[^\s,]*|[\d.]+[wxh])`)
	cssComment   = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssEscape    = regexp.MustCompile(`\\(?:([0-9a-fA-F]{1,6})\s?|([^\n]))`)
	cssLoads     = regexp.MustCompile(`(?i)@import|image-set\(|url\(\s*["']?\s*([^\s"')]{0,5})`)
)

// maxCSS is the size of the longest style that is searched for addresses.
const maxCSS = 1 << 20

// loadsFromWeb reports whether the picture of a message would show something
// that the message does not carry. When in doubt it would.
func loadsFromWeb(ctx context.Context, mailHTML string) bool {
	tokens := html.NewTokenizer(strings.NewReader(mailHTML))
	inStyle := false
	for ctx.Err() == nil {
		switch tokens.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			inStyle = token.DataAtom == atom.Style
			if slices.ContainsFunc(token.Attr, func(a html.Attribute) bool {
				return onWeb(a) || a.Key == "style" && cssOnWeb(a.Val) || linksToLoad(token.Data, a)
			}) {
				return true
			}
		case html.TextToken:
			if inStyle && cssOnWeb(string(tokens.Raw())) {
				return true
			}
		default:
			inStyle = false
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

// linksToLoad reports whether a is a link that is loaded and not only followed.
func linksToLoad(tag string, a html.Attribute) bool {
	switch tag {
	case "link", "image", "use", "feimage":
		return (a.Key == "href" || a.Key == "xlink:href") && !carried(a.Val)
	}
	return false
}

// carried reports whether an address needs nothing but the message.
func carried(address string) bool {
	address = strings.ToLower(strings.TrimLeft(addressNoise.Replace(address[:min(len(address), 64)]), " \f"))
	return address == "" || address[0] == '#' || strings.HasPrefix(address, "data:") || strings.HasPrefix(address, "cid:")
}

func cssOnWeb(css string) bool {
	if len(css) > maxCSS {
		return true
	}
	css = cssComment.ReplaceAllString(css, " ")
	if strings.Contains(css, `\`) {
		css = cssEscape.ReplaceAllStringFunc(css, func(match string) string {
			code, err := strconv.ParseUint(strings.TrimSpace(match[1:]), 16, 32)
			if err != nil {
				return match[1:]
			}
			return string(rune(code))
		})
	}
	return slices.ContainsFunc(cssLoads.FindAllStringSubmatch(css, -1), func(m []string) bool {
		return !strings.HasPrefix(strings.ToLower(m[0]), "url") || !carried(m[1])
	})
}

// filler writes the parts of a message into its HTML, as data URLs, where the
// HTML loads them by cid:. A part can be referred to any number of times, so it
// counts what the page will take before building any of it.
type filler struct {
	inline map[string][]byte
	remote bool              // images on the web may load
	urls   map[string]string // data URLs made so far, by Content-ID
	boxes  map[string]bool   // grey boxes made so far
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
	f := &filler{inline: inline, remote: remote, urls: map[string]string{}, boxes: map[string]bool{}}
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
	filled := !f.remote && (token.DataAtom == atom.Img || token.DataAtom == atom.Source) && f.greyOut(token)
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

// maxBoxes is how many different grey boxes a page has. Each takes the browser
// time to draw.
const maxBoxes = 200

// greyOut puts a grey box in place of an image that is on the web, for a browser
// marks one that it may not load as broken. It reports whether it did.
func (f *filler) greyOut(token *html.Token) bool {
	if !slices.ContainsFunc(token.Attr, onWeb) {
		return false
	}
	alt, width, height, hasWidth, hasSource := "", 0, 0, false, false
	token.Attr = slices.DeleteFunc(token.Attr, onWeb)
	for _, a := range token.Attr {
		switch a.Key {
		case "src":
			hasSource = true
		case "alt":
			alt = term.Truncate(term.Clean(a.Val, 0), maxAltWidth)
		case "width":
			hasWidth = true
			if n, ok := pixels("", a.Val); ok {
				width = max(n, 1)
			}
		case "height":
			if n, ok := pixels("", a.Val); ok {
				height = max(n, 1)
			}
		}
	}
	if token.DataAtom != atom.Img || hasSource {
		return true
	}
	if width == 0 || height == 0 {
		// The box has a height and no proportions, which a page that stretches it
		// to its own width would keep. Two attributes would give it some.
		token.Attr = slices.DeleteFunc(token.Attr, func(a html.Attribute) bool { return a.Key == "height" })
		width = 0
		if !hasWidth {
			natural := 24 + 7*utf8.RuneCountInString(alt)
			token.Attr = append(token.Attr, html.Attribute{Key: "width", Val: strconv.Itoa(natural)})
		}
	}
	box := greyBox(alt, width, height)
	if !f.boxes[box] {
		if len(f.boxes) >= maxBoxes {
			box = greyBox("", 0, 0)
		}
		f.boxes[box] = true
	}
	token.Attr = append(token.Attr, html.Attribute{Key: "src", Val: box})
	return true
}

// greyBox is the data URL of a box with words in it. One whose width is 0 is as
// wide as the page makes it.
func greyBox(words string, width, height int) string {
	size := fmt.Sprintf(`height="%d"`, cmp.Or(height, 24))
	if width != 0 {
		size += fmt.Sprintf(` width="%d"`, width)
	}
	words = strings.Map(func(r rune) rune {
		if r == 0xFFFE || r == 0xFFFF { // not allowed in XML
			return -1
		}
		return r
	}, words)
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" %s><rect width="100%%" height="100%%" fill="#dcdcdc"/>`+
		`<text x="50%%" y="50%%" text-anchor="middle" dominant-baseline="central" font-family="sans-serif" font-size="12" fill="#555">%s</text></svg>`,
		size, html.EscapeString(words))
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

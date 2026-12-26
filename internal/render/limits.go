package render

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"rex-mail/internal/term"
)

// A mail can be built to take for ever to lay out, or to fill memory. These are
// far beyond what mail written to be read reaches. What is left out is said.
const (
	maxTextBytes = 1 << 20 // of a plain body
	maxLineBytes = 64 << 10
	maxHTMLBytes = 8 << 20 // images can be written into the HTML
	maxElements  = 100_000
	maxLines     = 20_000 // of a laid out message
)

const (
	tooLong    = "[The rest of this message is too long to show.]"
	tooNested  = "[The HTML of this message is nested too deeply to read.]"
	lineCutOff = " [the rest of this line is too long to show]"

	picturesLeftOut = "[This message has too many pictures: not all pictures are shown.]"
)

// head is at most the first n bytes of s, ending on a whole character.
func head(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

// headHTML is s as far as it is small enough to read.
func headHTML(s string) (string, bool) {
	tokens := html.NewTokenizer(strings.NewReader(s))
	read, elements := 0, 0
	for {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			return s, false
		}
		start := read
		read += len(tokens.Raw())
		if kind == html.StartTagToken || kind == html.SelfClosingTagToken {
			elements++
		}
		if elements > maxElements || read > maxHTMLBytes {
			return s[:start], true
		}
	}
}

// cutTo keeps the first n lines of f and the images that are whole in them.
func (f fragment) cutTo(n int) fragment {
	if len(f.lines) <= n {
		return f
	}
	out := fragment{lines: f.lines[:n]}
	for _, img := range f.images {
		if img.Line+max(img.Rows, 1) <= n || img.Data == nil && img.Line < n {
			out.images = append(out.images, img)
		}
	}
	return out
}

// note adds a line of rex-mail's own to f.
func (f *fragment) note(text string, width int) {
	f.add(wrap([]run{{text: text, style: term.Style{Dim: true}}}, width))
}

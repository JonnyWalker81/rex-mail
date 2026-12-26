package render

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"

	"rex-mail/internal/term"
)

// maxSource is how many bytes of a message Source shows.
const maxSource = 256 << 10

var headerName = regexp.MustCompile(`^[!-9;-~]+:`)

// Source is a message as it arrived, header and body, broken into lines of at
// most width cells wherever it is that long. A control character shows as "·".
func Source(raw []byte, width int) []Line {
	width = max(width, minWidth)
	cut := max(len(raw)-maxSource, 0)
	raw = raw[:len(raw)-cut]

	var lines []Line
	inHeader := true
	for _, source := range bytes.Split(bytes.TrimRight(raw, "\r\n"), []byte("\n")) {
		text := expandTabs(toUTF8(bytes.TrimSuffix(source, []byte("\r"))))
		text = clean(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return '·'
			}
			return r
		}, text))
		inHeader = inHeader && text != ""

		name := 0
		if inHeader {
			name = len(headerName.FindString(text))
		}
		for _, row := range hardWrap(text, width) {
			var line Line
			if n := min(name, len(row)); n > 0 {
				line.Spans = []Span{{Text: row[:n], Style: term.Style{Bold: true}}}
				row, name = row[n:], name-n
			}
			if row != "" {
				line.Spans = append(line.Spans, Span{Text: row})
			}
			lines = append(lines, line)
		}
	}
	if cut > 0 {
		lines = append(lines, Line{Spans: []Span{{Text: fmt.Sprintf("[%d more bytes are not shown]", cut), Style: term.Style{Dim: true}}}})
	}
	return lines
}

// hardWrap cuts s into rows of at most width cells.
func hardWrap(s string, width int) []string {
	var rows []string
	start, end, used := 0, 0, 0
	for graphemes := uniseg.NewGraphemes(s); graphemes.Next(); {
		g := graphemes.Str()
		w := term.Width(g)
		if used+w > width {
			rows, start, used = append(rows, s[start:end]), end, 0
		}
		end += len(g)
		used += w
	}
	return append(rows, s[start:])
}

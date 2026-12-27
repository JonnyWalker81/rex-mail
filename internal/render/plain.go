package render

import (
	"strings"

	"rex-mail/internal/term"
)

// maxQuoteDepth is how many quote bars are drawn.
const maxQuoteDepth = 20

// quotedLine is a line of plain text without its quote marks.
type quotedLine struct {
	depth int
	text  string
}

func plainBlocks(m Mail) []block {
	text := strings.Trim(m.Plain, "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var lines []quotedLine
	var last strings.Builder // the text of the last line, which may be joined
	end := func() {
		if n := len(lines); n > 0 {
			lines[n-1].text = last.String()
			last.Reset()
		}
	}
	open := false // the line before is flowed and continues
	for _, raw := range strings.Split(text, "\n") {
		line := unquote(raw)
		if m.flowed && line.depth == 0 {
			line.text = strings.TrimPrefix(line.text, " ") // space-stuffing
		}
		// A line that ends in a space continues on the next (RFC 3676), except
		// for the mark before a signature.
		signature := line.text == "-- "
		flowed := m.flowed && !signature && strings.HasSuffix(line.text, " ")
		if flowed && m.delSp {
			line.text = strings.TrimSuffix(line.text, " ")
		}
		if !open || signature || lines[len(lines)-1].depth != line.depth {
			end()
			lines = append(lines, quotedLine{depth: line.depth})
		}
		last.WriteString(line.text)
		open = flowed
	}
	end()
	return quoteBlocks(lines, 0)
}

// unquote takes the quote marks off a line. They may be written ">>" or "> >".
func unquote(line string) quotedLine {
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
	return quotedLine{depth, line}
}

// quoteBlocks turns lines quoted at least depth times into paragraphs and
// quotes.
func quoteBlocks(lines []quotedLine, depth int) []block {
	var out []block
	for len(lines) > 0 {
		deeper := lines[0].depth > depth
		n := 1
		for n < len(lines) && (lines[n].depth > depth) == deeper {
			n++
		}
		if deeper && depth < maxQuoteDepth {
			out = append(out, quote{quoteBlocks(lines[:n], depth+1)})
		} else {
			p := &paragraph{}
			for _, l := range lines[:n] {
				text, cut := head(l.text, maxLineBytes)
				runs := autolink(term.Clean(expandTabs(text), 0), term.Style{})
				if cut {
					runs = append(runs, run{text: lineCutOff, style: term.Style{Dim: true}})
				}
				p.lines = append(p.lines, runs)
			}
			out = append(out, p)
		}
		lines = lines[n:]
	}
	return out
}

// expandTabs puts spaces up to the next multiple of eight columns for each tab.
func expandTabs(line string) string {
	if !strings.Contains(line, "\t") {
		return line
	}
	var b strings.Builder
	column := 0
	for i, part := range strings.Split(line, "\t") {
		if i > 0 {
			pad := 8 - column%8
			b.WriteString(strings.Repeat(" ", pad))
			column += pad
		}
		b.WriteString(part)
		column += term.Width(part)
	}
	return b.String()
}

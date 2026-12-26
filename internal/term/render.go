package term

import (
	"bytes"
	"fmt"
	"slices"
	"unicode/utf8"
)

// setup is the state that a repaint puts the terminal in: the alternate screen,
// no cursor, no wrapping at the last column, and the input modes. Each part can
// be sent again.
const setup = "\x1b[?1049h\x1b[?25l\x1b[?7l" + inputModes

// Synchronized output: the terminal shows a frame only once all of it arrived.
const (
	beginFrame = "\x1b[?2026h"
	endFrame   = "\x1b[?2026l"
)

// Renderer turns screens into the bytes that change the terminal from the last
// screen to the next.
type Renderer struct {
	shown *Screen // nil when the terminal's content is unknown
}

// Reset makes the next Render repaint everything.
func (r *Renderer) Reset() { r.shown = nil }

// Render returns nil if next looks like the screen rendered before it.
func (r *Renderer) Render(next *Screen) []byte {
	var b bytes.Buffer
	b.WriteString(beginFrame)
	old := r.shown
	if old == nil || old.size != next.size {
		b.WriteString(setup + "\x1b[0m\x1b[2J")
		old = NewScreen(next.size)
	}
	r.shown = &Screen{size: next.size, cells: slices.Clone(next.cells)}

	var (
		columns = next.size.Columns
		at      = -1 // cell index of the cursor, or -1 if unknown
		style   Style
		link    string
	)
	for i := 0; i < len(next.cells); i++ {
		cell := next.cells[i]
		width := 1
		if i%columns+1 < columns && next.cells[i+1].Grapheme == "" {
			width = 2
		}
		if slices.Equal(next.cells[i:i+width], old.cells[i:i+width]) {
			i += width - 1
			continue
		}
		if at != i {
			fmt.Fprintf(&b, "\x1b[%d;%dH", i/columns+1, i%columns+1)
		}
		if cell.Style != style {
			style = cell.Style
			writeStyle(&b, style)
		}
		if cell.Link != link {
			link = cell.Link
			writeLink(&b, link)
		}
		b.WriteString(cell.Grapheme)
		// The terminal may count a wide or combined grapheme differently. Placing
		// the cursor again keeps such a difference inside its own cells.
		at = i + 1
		if width == 2 || utf8.RuneCountInString(cell.Grapheme) > 1 || at%columns == 0 {
			at = -1
		}
		i += width - 1
	}

	if b.Len() == len(beginFrame) {
		return nil
	}
	if link != "" {
		writeLink(&b, "")
	}
	if style != (Style{}) {
		b.WriteString("\x1b[0m")
	}
	b.WriteString(endFrame)
	return b.Bytes()
}

// writeStyle writes the SGR sequence that replaces the current style.
func writeStyle(b *bytes.Buffer, s Style) {
	b.WriteString("\x1b[0")
	for _, a := range []struct {
		on   bool
		code string
	}{{s.Bold, ";1"}, {s.Dim, ";2"}, {s.Italic, ";3"}, {s.Underline, ";4"}, {s.Inverse, ";7"}} {
		if a.on {
			b.WriteString(a.code)
		}
	}
	writeColor(b, 38, s.FG)
	writeColor(b, 48, s.BG)
	b.WriteByte('m')
}

func writeColor(b *bytes.Buffer, parameter int, c Color) {
	switch c.kind {
	case paletteColor:
		fmt.Fprintf(b, ";%d;5;%d", parameter, c.r)
	case rgbColor:
		fmt.Fprintf(b, ";%d;2;%d;%d;%d", parameter, c.r, c.g, c.b)
	}
}

// writeLink starts an OSC 8 hyperlink, or ends the current one if url is empty.
func writeLink(b *bytes.Buffer, url string) {
	fmt.Fprintf(b, "\x1b]8;;%s\x1b\\", url)
}

// Package term is rex-mail's view of the block's terminal: a grid of cells to
// draw on, and the VT bytes that show it.
package term

import (
	"slices"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

// Size is a screen size in cells.
type Size struct{ Columns, Rows int }

// CellSize is the size of one cell in pixels.
type CellSize struct{ Width, Height int }

// Color is the terminal's default (the zero value), a palette entry or RGB.
type Color struct {
	kind    colorKind
	r, g, b uint8 // a palette index is kept in r
}

type colorKind uint8

const (
	defaultColor colorKind = iota
	paletteColor
	rgbColor
)

// Palette is one of the terminal's 256 colours.
func Palette(index uint8) Color { return Color{kind: paletteColor, r: index} }

// RGB is a 24-bit colour.
func RGB(r, g, b uint8) Color { return Color{kind: rgbColor, r: r, g: g, b: b} }

// Style is how a cell looks.
type Style struct {
	FG, BG                                Color
	Bold, Dim, Italic, Underline, Inverse bool
}

// Span is text in one style, linked to a URL if Link is set.
type Span struct {
	Text  string
	Style Style
	Link  string
}

// Cell is one column of one row. A wide grapheme fills two cells; the second
// has an empty Grapheme.
type Cell struct {
	Grapheme string
	Style    Style
	Link     string
}

var blank = Cell{Grapheme: " "}

// Screen is a grid of cells.
type Screen struct {
	size   Size
	cells  []Cell
	images []Image // that the terminal is to store
}

// NewScreen returns a blank screen.
func NewScreen(size Size) *Screen {
	size.Columns, size.Rows = max(size.Columns, 0), max(size.Rows, 0)
	return &Screen{size: size, cells: slices.Repeat([]Cell{blank}, size.Columns*size.Rows)}
}

// Size is the screen's size.
func (s *Screen) Size() Size { return s.size }

// Cell returns the cell at column x of row y, both counted from 0.
func (s *Screen) Cell(x, y int) Cell { return s.cells[y*s.size.Columns+x] }

// Text is the screen without its styles: one line per row, trailing spaces
// removed.
func (s *Screen) Text() string {
	var b strings.Builder
	for y := range s.size.Rows {
		var line strings.Builder
		for x := range s.size.Columns {
			line.WriteString(s.Cell(x, y).Grapheme)
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// All is the region that covers the whole screen.
func (s *Screen) All() Region { return Region{s: s, w: s.size.Columns, h: s.size.Rows} }

// set puts a grapheme of the given width at x, y. Overwriting half of a wide
// grapheme blanks its other half.
func (s *Screen) set(x, y, width int, c Cell) {
	row := s.cells[y*s.size.Columns:][:s.size.Columns]
	if row[x].Grapheme == "" {
		row[x-1].Grapheme = " "
	}
	if end := x + width; end < len(row) && row[end].Grapheme == "" {
		row[end].Grapheme = " "
	}
	row[x] = c
	if width == 2 {
		row[x+1] = Cell{Style: c.Style, Link: c.Link}
	}
}

// Region is a rectangle of a screen. Drawing in it is clipped to it, and
// coordinates count from its top left cell.
type Region struct {
	s          *Screen
	x, y, w, h int
}

// Size is the region's size.
func (r Region) Size() Size { return Size{Columns: r.w, Rows: r.h} }

// Sub is the part of r that starts at x, y and is at most size large.
func (r Region) Sub(x, y int, size Size) Region {
	x, y = min(max(x, 0), r.w), min(max(y, 0), r.h)
	return Region{
		s: r.s, x: r.x + x, y: r.y + y,
		w: min(max(size.Columns, 0), r.w-x),
		h: min(max(size.Rows, 0), r.h-y),
	}
}

// Fill blanks the region in a style.
func (r Region) Fill(style Style) {
	for y := range r.h {
		for x := range r.w {
			r.s.set(r.x+x, r.y+y, 1, Cell{Grapheme: " ", Style: style})
		}
	}
}

// Print writes spans on row y from column x and returns the column after the
// last one written. Text that does not fit is cut. Control characters and
// other graphemes that take no cell are dropped, so that text from a mail
// cannot send the terminal a command, and so are image placeholders, so that it
// cannot show an image.
func (r Region) Print(x, y int, spans ...Span) int {
	if y < 0 || y >= r.h || x < 0 {
		return x
	}
	for _, span := range spans {
		link := span.Link
		if strings.ContainsFunc(link, unicode.IsControl) {
			link = ""
		}
		for g, width := range graphemes(span.Text) {
			if x+width > r.w {
				if x < r.w { // a wide grapheme with one column left
					r.s.set(r.x+x, r.y+y, 1, Cell{Grapheme: " ", Style: span.Style})
					x++
				}
				return x
			}
			r.s.set(r.x+x, r.y+y, width, Cell{Grapheme: g, Style: span.Style, Link: link})
			x += width
		}
	}
	return x
}

// graphemes yields the visible grapheme clusters of s with their widths in
// cells. A tab is one space.
func graphemes(s string) func(func(string, int) bool) {
	return func(yield func(string, int) bool) {
		s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\t", " ")
		state := -1
		for s != "" {
			var g string
			var width int
			g, s, width, state = uniseg.FirstGraphemeClusterInString(s, state)
			// Rex draws keycaps two cells wide, which uniseg does not.
			if strings.HasSuffix(g, "\uFE0F\u20E3") {
				width = 2
			}
			// The placeholder need not lead its cluster: a prepended mark can.
			if width == 0 || strings.ContainsRune(g, placeholder) {
				continue
			}
			if !yield(firstRunes(g, maxClusterRunes), min(width, 2)) {
				return
			}
		}
	}
}

// maxClusterRunes is far more than any character that is written needs, and
// keeps one cell from holding thousands of combining marks.
const maxClusterRunes = 32

func firstRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// Width is the number of cells that s fills.
func Width(s string) int {
	total := 0
	for _, width := range graphemes(s) {
		total += width
	}
	return total
}

// Cut splits the visible graphemes of s before the first one that does not fit
// in width cells.
func Cut(s string, width int) (head, tail string) {
	var h, t strings.Builder
	used := 0
	for g, w := range graphemes(s) {
		if used += w; used <= width {
			h.WriteString(g)
		} else {
			t.WriteString(g)
		}
	}
	return h.String(), t.String()
}

// Rows breaks the visible graphemes of s into rows of at most width cells, or
// of one grapheme where that is wider.
func Rows(s string, width int) []string {
	var rows []string
	var row strings.Builder
	used := 0
	for g, w := range graphemes(s) {
		if used > 0 && used+w > width {
			rows = append(rows, row.String())
			row.Reset()
			used = 0
		}
		row.WriteString(g)
		used += w
	}
	return append(rows, row.String())
}

// Truncate cuts s to at most width cells, ending it with "…" if it was cut.
func Truncate(s string, width int) string {
	if Width(s) <= width {
		return s
	}
	if width < 1 {
		return ""
	}
	head, _ := Cut(s, width-1)
	return head + "…"
}

// Package term is rex-mail's view of the block's terminal: a grid of cells to
// draw on, and the VT bytes that show it.
package term

import (
	"image/color"
	"strings"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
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

// cell is a grapheme in the style and link of s.
func (s Span) cell(grapheme string, width int) *uv.Cell {
	c := &uv.Cell{Content: grapheme, Width: width, Link: uv.Link{URL: s.Link}}
	c.Style.Fg, c.Style.Bg = s.Style.FG.color(), s.Style.BG.color()
	for _, a := range []struct {
		on   bool
		attr uint8
	}{{s.Style.Bold, uv.AttrBold}, {s.Style.Dim, uv.AttrFaint}, {s.Style.Italic, uv.AttrItalic}, {s.Style.Inverse, uv.AttrReverse}} {
		if a.on {
			c.Style.Attrs |= a.attr
		}
	}
	if s.Style.Underline {
		c.Style.Underline = uv.UnderlineSingle
	}
	return c
}

func (c Color) color() color.Color {
	switch c.kind {
	case paletteColor:
		return ansi.IndexedColor(c.r)
	case rgbColor:
		return color.RGBA{R: c.r, G: c.g, B: c.b, A: 0xFF}
	}
	return nil
}

// Screen is a grid of cells that only this package draws on, so that Region.Print
// is the one way for text to get there.
type Screen struct {
	cells  *uv.Buffer
	images []Image // that the terminal is to store
}

// NewScreen returns a blank screen.
func NewScreen(size Size) *Screen {
	return &Screen{cells: uv.NewBuffer(max(size.Columns, 0), max(size.Rows, 0))}
}

// Size is the screen's size.
func (s *Screen) Size() Size { return Size{Columns: s.cells.Width(), Rows: s.cells.Height()} }

// Cell returns the cell at column x of row y, both counted from 0. A wide
// grapheme fills two; the second has no Content.
func (s *Screen) Cell(x, y int) uv.Cell { return *s.cells.CellAt(x, y) }

// set puts c at column x of row y. A wide grapheme that loses one of its cells
// to c leaves the other one blank.
func (s *Screen) set(x, y int, c *uv.Cell) {
	// SetCell sees to the grapheme under x, and not to one that starts under the
	// second half of c.
	if c.Width == 2 {
		if next := s.cells.CellAt(x+1, y); next != nil && next.Width == 2 {
			blank := *next
			blank.Empty()
			s.cells.SetCell(x+1, y, &blank)
		}
	}
	s.cells.SetCell(x, y, c)
}

// Text is the screen without its styles: one line per row, trailing spaces
// removed.
func (s *Screen) Text() string {
	var b strings.Builder
	size := s.Size()
	for y := range size.Rows {
		var line strings.Builder
		for x := range size.Columns {
			line.WriteString(s.Cell(x, y).Content)
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// All is the region that covers the whole screen.
func (s *Screen) All() Region { return Region{s: s, w: s.Size().Columns, h: s.Size().Rows} }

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
			r.s.set(r.x+x, r.y+y, Span{Style: style}.cell(" ", 1))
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
		if !utf8.ValidString(span.Link) || strings.ContainsFunc(span.Link, unicode.IsControl) {
			span.Link = ""
		}
		for g, width := range graphemes(span.Text) {
			if x+width > r.w {
				if x < r.w { // a wide grapheme with one column left
					r.s.set(r.x+x, r.y+y, Span{Style: span.Style}.cell(" ", 1))
					x++
				}
				return x
			}
			r.s.set(r.x+x, r.y+y, span.cell(g, width))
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

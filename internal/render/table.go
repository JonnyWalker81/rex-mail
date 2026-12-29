package render

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"rex-mail/internal/term"
)

const (
	columnGap = 2
	// A column is not made narrower than its longest word, up to this.
	maxWordWidth = 16
)

// table is a table of data, laid out in columns. A table that only places
// things on the page does not become one.
type table struct {
	rows    [][]cell
	columns int
}

type cell struct {
	blocks        []block
	span          int // columns it covers
	header, right bool
}

func (w *walker) table(n *html.Node, st state, b *builder) {
	b.flush()
	var rows [][]cell
	var walkRows func(*html.Node, state)
	walkRows = func(n *html.Node, st state) {
		for c := range n.ChildNodes() {
			css := styleOf(c)
			switch {
			case c.Type != html.ElementNode || hidden(c, css):
				w.node(c, st, b)
			case c.DataAtom == atom.Tbody || c.DataAtom == atom.Thead || c.DataAtom == atom.Tfoot:
				walkRows(c, st.enter(c, css, true))
			case c.DataAtom == atom.Tr:
				rows = append(rows, w.row(c, st.enter(c, css, true)))
			default: // a caption
				w.node(c, st, b)
			}
		}
	}
	walkRows(n, st)
	b.flush()

	if t, ok := dataTable(n, rows); ok {
		b.add(t)
		return
	}
	for _, row := range rows {
		for _, c := range row {
			b.blocks = append(b.blocks, c.blocks...)
		}
	}
}

func (w *walker) row(tr *html.Node, st state) []cell {
	var row []cell
	for c := range tr.ChildNodes() {
		if c.DataAtom != atom.Td && c.DataAtom != atom.Th {
			continue
		}
		content := builder{misleading: w.misleading}
		w.node(c, st, &content)
		content.flush()
		content.blocks = slices.DeleteFunc(content.blocks, func(b block) bool { return b == block(gap{}) })
		span, err := strconv.Atoi(attr(c, "colspan"))
		if err != nil {
			span = 1
		}
		row = append(row, cell{
			blocks: content.blocks,
			span:   min(max(span, 1), 100),
			header: c.DataAtom == atom.Th,
			right:  attr(c, "align") == "right" || styleOf(c)["text-align"] == "right",
		})
	}
	return row
}

// dataTable reports whether rows are data to read in columns: every cell is
// plain text, there are at least two columns with something in them, and the
// table has headings, a border or rows of one shape. Mail uses other tables to
// place things, and those read better one cell after another.
func dataTable(n *html.Node, rows [][]cell) (*table, bool) {
	if role := attr(n, "role"); role == "presentation" || role == "none" {
		return nil, false
	}
	for c := range n.Descendants() {
		if c.DataAtom == atom.Table {
			return nil, false
		}
	}
	rows = slices.DeleteFunc(slices.Clone(rows), func(row []cell) bool {
		return !slices.ContainsFunc(row, func(c cell) bool { return len(c.blocks) > 0 })
	})
	columns, headed := 0, false
	var widths []int
	for _, row := range rows {
		width := 0
		for _, c := range row {
			width += c.span
			headed = headed || c.header
			if len(c.blocks) > 1 {
				return nil, false
			}
			if len(c.blocks) == 1 {
				if _, ok := c.blocks[0].(*paragraph); !ok {
					return nil, false
				}
			}
		}
		widths = append(widths, width)
		columns = max(columns, width)
	}
	used := make([]bool, columns)
	for _, row := range rows {
		at := 0
		for _, c := range row {
			if len(c.blocks) > 0 {
				used[at] = true
			}
			at += c.span
		}
	}
	filled := len(slices.DeleteFunc(used, func(u bool) bool { return !u }))

	border := attr(n, "border")
	regular := len(rows) > 1 && !slices.ContainsFunc(widths, func(w int) bool { return w != columns })
	if filled < 2 || !headed && !regular && (border == "" || border == "0") {
		return nil, false
	}
	return &table{rows: rows, columns: columns}, true
}

func (t *table) spaced() bool { return true }

func (t *table) layout(ctx context.Context, width int) fragment {
	widths, ok := t.columnWidths(width)
	if !ok {
		return t.records(ctx, width)
	}
	var f fragment
	for i, row := range t.rows {
		if f.full(ctx) {
			break
		}
		f.add(layoutRow(ctx, row, widths))
		if i == 0 && headings(row) && len(t.rows) > 1 {
			total := -columnGap
			for _, w := range widths {
				if w > 0 {
					total += w + columnGap
				}
			}
			f.add(rule{}.layout(ctx, total))
		}
	}
	return f
}

// headings reports whether every cell with something in it is a heading.
func headings(row []cell) bool {
	return !slices.ContainsFunc(row, func(c cell) bool { return !c.header && len(c.blocks) > 0 })
}

// columnWidths shares width between the columns: what each needs if that fits,
// and otherwise at least its longest word. An empty column takes nothing.
func (t *table) columnWidths(width int) ([]int, bool) {
	wanted, least := make([]int, t.columns), make([]int, t.columns)
	need := func(at int, c cell) {
		natural, word := c.blocks[0].(*paragraph).measure()
		wanted[at] = max(wanted[at], natural)
		least[at] = max(least[at], min(word, maxWordWidth))
	}
	// Cells over one column set the widths. A wider cell counts only where no
	// other cell has given its columns any width.
	for _, wide := range []bool{false, true} {
		for _, row := range t.rows {
			at := 0
			for _, c := range row {
				if len(c.blocks) == 1 && (c.span > 1) == wide &&
					!(wide && slices.ContainsFunc(wanted[at:at+c.span], func(w int) bool { return w > 0 })) {
					need(at, c)
				}
				at += c.span
			}
		}
	}
	room, sumWanted, sumLeast := width+columnGap, 0, 0
	for i := range wanted {
		if wanted[i] > 0 {
			room -= columnGap
			sumWanted += wanted[i]
			sumLeast += least[i]
		}
	}
	if sumWanted <= room {
		return wanted, true
	}
	if sumLeast > room {
		return nil, false
	}
	widths := make([]int, t.columns)
	for i := range widths {
		widths[i] = least[i] + (wanted[i]-least[i])*(room-sumLeast)/(sumWanted-sumLeast)
	}
	return widths, true
}

// measure is the width that p takes unwrapped, and that of its longest word.
func (p *paragraph) measure() (natural, word int) {
	for _, line := range p.lines {
		var text strings.Builder
		for _, r := range line {
			text.WriteString(r.text)
		}
		natural = max(natural, term.Width(strings.TrimRight(text.String(), " ")))
		rest, state := text.String(), -1
		for rest != "" {
			var segment string
			segment, rest, _, state = uniseg.FirstLineSegmentInString(rest, state)
			word = max(word, term.Width(strings.TrimRight(segment, " ")))
		}
	}
	return natural, word
}

// layoutRow puts the cells of a row side by side.
func layoutRow(ctx context.Context, row []cell, widths []int) fragment {
	var out fragment
	x, at := 0, 0
	for _, c := range row {
		width := -columnGap
		for _, w := range widths[at:min(at+c.span, len(widths))] {
			if w > 0 {
				width += w + columnGap
			}
		}
		at += c.span
		if width <= 0 {
			continue
		}
		f := layout(ctx, c.blocks, width)
		shift := make([]int, len(f.lines)) // of each line, to the right
		for len(out.lines) < len(f.lines) {
			out.lines = append(out.lines, Line{})
		}
		for i, line := range f.lines {
			pad := x - lineWidth(out.lines[i])
			if c.right {
				pad += width - lineWidth(line)
			}
			shift[i] = lineWidth(out.lines[i]) + pad
			if len(line.Spans) == 0 {
				continue
			}
			if pad > 0 {
				out.lines[i].Spans = append(out.lines[i].Spans, Span{Text: strings.Repeat(" ", pad)})
			}
			out.lines[i].Spans = append(out.lines[i].Spans, line.Spans...)
		}
		for _, img := range f.images {
			img.Column += shift[img.Line]
			out.images = append(out.images, img)
		}
		x += width + columnGap
	}
	return out
}

func lineWidth(l Line) int {
	width := 0
	for _, s := range l.Spans {
		width += term.Width(s.Text)
	}
	return width
}

// records lays out a table too wide for its columns as one "heading: value"
// block for each row.
// maxHeadingWidth is how much of a heading is repeated in each record.
const maxHeadingWidth = 60

func (t *table) records(ctx context.Context, width int) fragment {
	var names []string
	rows := t.rows
	if len(rows) > 1 && headings(rows[0]) {
		at := 0
		names = make([]string, t.columns)
		for _, c := range rows[0] {
			if len(c.blocks) == 1 {
				var name strings.Builder
				for _, line := range c.blocks[0].(*paragraph).lines {
					for _, r := range line {
						name.WriteString(r.text)
					}
				}
				names[at] = term.Truncate(strings.TrimSpace(name.String()), maxHeadingWidth)
			}
			at += c.span
		}
		rows = rows[1:]
	}
	var out fragment
	for _, row := range rows {
		if out.full(ctx) {
			break
		}
		var record fragment
		at := 0
		for _, c := range row {
			if len(c.blocks) == 1 {
				p := *c.blocks[0].(*paragraph)
				if names != nil && names[at] != "" {
					p.lines = slices.Clone(p.lines)
					p.lines[0] = append([]run{{text: names[at] + ": ", style: term.Style{Dim: true}}}, p.lines[0]...)
				}
				record.add(p.layout(ctx, width))
			}
			at += c.span
		}
		if len(out.lines) > 0 {
			out.lines = append(out.lines, Line{})
		}
		out.add(record)
	}
	return out
}

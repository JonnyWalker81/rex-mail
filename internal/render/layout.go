package render

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"

	"rex-mail/internal/term"
)

// minWidth is the narrowest text that indented blocks are squeezed to.
const minWidth = 8

// A message body, plain or HTML, becomes a tree of blocks, and layout turns the
// tree into lines.
type block interface {
	layout(ctx context.Context, width int) fragment
	spaced() bool // wants a blank line before and after
}

// fragment is the lines that a block takes, and the images in them. Image
// positions count from the fragment's own top left.
type fragment struct {
	lines  []Line
	images []ImageRef
}

// full reports whether nothing more is to be put in f.
func (f *fragment) full(ctx context.Context) bool {
	return len(f.lines) > maxLines || ctx.Err() != nil
}

// add puts g under f.
func (f *fragment) add(g fragment) {
	for _, img := range g.images {
		img.Line += len(f.lines)
		f.images = append(f.images, img)
	}
	f.lines = append(f.lines, g.lines...)
}

// indent puts first before the first line of f and rest, which is as wide,
// before the others.
func (f fragment) indent(first, rest Span) fragment {
	for i := range f.lines {
		prefix := rest
		if i == 0 {
			prefix = first
		}
		if len(f.lines[i].Spans) == 0 {
			prefix.Text = strings.TrimRight(prefix.Text, " ")
		}
		if prefix.Text != "" {
			f.lines[i].Spans = append([]Span{prefix}, f.lines[i].Spans...)
		}
	}
	for i := range f.images {
		f.images[i].Column += term.Width(first.Text)
	}
	return f
}

func layout(ctx context.Context, blocks []block, width int) fragment {
	var out fragment
	spaced := false
	for _, b := range blocks {
		if out.full(ctx) {
			break
		}
		f := b.layout(ctx, width)
		if len(f.lines) == 0 {
			spaced = spaced || b == block(gap{})
			continue
		}
		if len(out.lines) > 0 && (spaced || b.spaced()) {
			out.lines = append(out.lines, Line{})
		}
		out.add(f)
		spaced = b.spaced()
	}
	return out
}

// run is text in one style, before it has been broken into lines.
type run struct {
	text    string
	style   term.Style
	link    string
	refused string    // see state
	img     *ImageRef // the image that this text stands for
}

// paragraph is text that wraps. Each of its lines starts a new row.
type paragraph struct {
	lines  [][]run
	margin bool
}

func (p *paragraph) spaced() bool { return p.margin }

func (p *paragraph) layout(ctx context.Context, width int) fragment {
	var f fragment
	for _, line := range p.lines {
		if f.full(ctx) {
			break
		}
		f.add(wrap(line, width))
	}
	return f
}

// wrap breaks runs into lines of at most width cells, where Unicode allows a
// line break if it can.
func wrap(runs []run, width int) fragment {
	var text strings.Builder
	for _, r := range runs {
		text.WriteString(r.text)
	}

	var out fragment
	start, end, used := 0, 0, 0
	first, offset := 0, 0 // the run that holds byte start, and where it begins
	breakLine := func() {
		for first < len(runs) && offset+len(runs[first].text) <= start {
			offset += len(runs[first].text)
			first++
		}
		out.add(cut(runs[first:], start-offset, end-offset))
		start, used = end, 0
	}
	rest, state := text.String(), -1
	for rest != "" {
		var word string
		word, rest, _, state = uniseg.FirstLineSegmentInString(rest, state)
		fit := term.Width(strings.TrimRight(word, " "))
		if used > 0 && used+fit > width {
			breakLine()
		}
		if fit <= width {
			end += len(word)
			used += term.Width(word)
			continue
		}
		for graphemes := uniseg.NewGraphemes(word); graphemes.Next(); {
			g := graphemes.Str()
			w := term.Width(g)
			if used > 0 && used+w > width {
				breakLine()
			}
			end += len(g)
			used += w
		}
	}
	breakLine()
	return out
}

// cut is the line made of bytes start to end of the runs' text.
func cut(runs []run, start, end int) fragment {
	var line Line
	var images []ImageRef
	var text strings.Builder // of the last span
	offset, column := 0, 0
	for _, r := range runs {
		if offset >= end {
			break
		}
		from, to := max(start-offset, 0), min(end-offset, len(r.text))
		offset += len(r.text)
		if from >= to {
			continue
		}
		if r.img != nil && from == 0 {
			img := *r.img
			img.Column = column
			images = append(images, img)
		}
		part := r.text[from:to]
		column += term.Width(part)
		if n := len(line.Spans); n == 0 || line.Spans[n-1].Style != r.style || line.Spans[n-1].Link != r.link {
			if n > 0 {
				line.Spans[n-1].Text = text.String()
				text.Reset()
			}
			line.Spans = append(line.Spans, Span{Style: r.style, Link: r.link})
		}
		text.WriteString(part)
	}
	if n := len(line.Spans); n > 0 {
		line.Spans[n-1].Text = text.String()
	}
	for n := len(line.Spans); n > 0; n = len(line.Spans) {
		line.Spans[n-1].Text = strings.TrimRight(line.Spans[n-1].Text, " ")
		if line.Spans[n-1].Text != "" {
			break
		}
		line.Spans = line.Spans[:n-1]
	}
	for i := range line.Spans {
		line.Spans[i].Text = strings.ReplaceAll(line.Spans[i].Text, "\u00A0", " ")
	}
	return fragment{lines: []Line{line}, images: images}
}

// blank reports whether a line of runs shows nothing.
func blank(line []run) bool {
	for _, r := range line {
		if strings.ContainsFunc(r.text, func(c rune) bool { return !unicode.IsSpace(c) && !unicode.Is(unicode.Cf, c) }) {
			return false
		}
	}
	return true
}

// gap is a blank line that the message asks for.
type gap struct{}

func (gap) spaced() bool                         { return true }
func (gap) layout(context.Context, int) fragment { return fragment{} }

// quote is quoted text, dimmed behind a bar.
type quote struct{ blocks []block }

func (quote) spaced() bool { return false }

func (q quote) layout(ctx context.Context, width int) fragment {
	const bar = "│ "
	indented := width-term.Width(bar) >= minWidth
	if indented {
		width -= term.Width(bar)
	}
	f := layout(ctx, q.blocks, width)
	for _, line := range f.lines {
		for i := range line.Spans {
			line.Spans[i].Style.Dim = true
		}
	}
	if !indented {
		return f
	}
	prefix := Span{Text: bar, Style: term.Style{Dim: true}}
	return f.indent(prefix, prefix)
}

type rule struct{}

func (rule) spaced() bool { return true }

func (rule) layout(_ context.Context, width int) fragment {
	return fragment{lines: []Line{{Spans: []Span{{Text: strings.Repeat("─", width), Style: term.Style{Dim: true}}}}}}
}

type list struct {
	ordered bool
	start   int
	items   [][]block
	nested  bool
}

func (l *list) spaced() bool { return !l.nested }

func (l *list) layout(ctx context.Context, width int) fragment {
	digits := len(fmt.Sprint(l.start + len(l.items) - 1))
	var out fragment
	for i, item := range l.items {
		if out.full(ctx) {
			break
		}
		marker := "• "
		if l.ordered {
			marker = fmt.Sprintf("%*d. ", digits, l.start+i)
		}
		if width-len(marker) < minWidth {
			out.add(layout(ctx, item, width))
			continue
		}
		space := strings.Repeat(" ", term.Width(marker))
		out.add(layout(ctx, item, width-len(space)).indent(Span{Text: marker}, Span{Text: space}))
	}
	return out
}

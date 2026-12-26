package render

import "rex-mail/internal/term"

// Doc is a message laid out to a width. No span holds a control character, and
// every link is http, https or mailto.
type Doc struct {
	Lines  []Line
	Images []ImageRef
}

// Line is one row of cells, no wider than the width asked for.
type Line struct {
	Spans []Span
}

// Span is text in one style, linked to a URL if Link is set.
type Span = term.Span

// TextOptions says how to lay a message out.
type TextOptions struct {
	Width  int
	Images ImagePolicy
	Light  bool // the terminal's background is light, not dark
}

// Text lays out the HTML body of m, or its plain body if there is no HTML or
// the HTML shows nothing.
func Text(m Mail, opts TextOptions) Doc {
	width := max(opts.Width, minWidth)
	var f fragment
	if m.HTML != "" {
		f = layout(htmlBlocks(m, opts), width)
	}
	if len(f.lines) == 0 {
		f = layout(plainBlocks(m), width)
	}
	return Doc{Lines: f.lines, Images: f.images}
}

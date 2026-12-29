package render

import (
	"context"

	"rex-mail/internal/term"
)

// Doc is a message laid out to a width. No span holds a control character, and
// every link passes remote.Openable.
type Doc struct {
	Lines  []Line
	Images []ImageRef
	// Remote is the addresses of the images that the HTML loads from the web,
	// less its tracking pixels.
	Remote []string
	// Web says that the picture of the message would show something from the web.
	Web bool
	// Misleading has the addresses of the links whose words name another one.
	Misleading map[string]bool
}

// Line is one row of cells, no wider than the width asked for.
type Line struct {
	Spans []Span
}

// Span is text in one style, linked to a URL if Link is set.
type Span = term.Span

// TextOptions says how to lay a message out.
type TextOptions struct {
	Width int
	// Remote has the data of remote images by their address. Text fetches
	// nothing itself.
	Remote map[string][]byte
}

// Text lays out the HTML body of m, or its plain body if there is no HTML or
// the HTML shows nothing. It stops early if ctx ends, and what it returns then
// is of no use.
func Text(ctx context.Context, m Mail, opts TextOptions) Doc {
	width := max(opts.Width, minWidth)
	var f fragment
	var remote []string
	cut, nested, leftOut, web := false, false, false, false
	var misleading map[string]bool
	if m.HTML != "" {
		var body string
		body, cut = headHTML(m.HTML)
		web = cut || loadsFromWeb(ctx, body)
		blocks, w, err := htmlBlocks(ctx, body, m.Inline, opts)
		// Reading a string fails only when elements are nested past the limit.
		nested = err != nil
		f, remote, leftOut = layout(ctx, blocks, width), w.wanted, w.leftOut
		misleading = w.misleading
	}
	if len(f.lines) == 0 {
		var plainCut bool
		m.Plain, plainCut = head(m.Plain, maxTextBytes)
		cut = cut || plainCut
		f = layout(ctx, plainBlocks(m), width)
	}
	if len(f.lines) > maxLines {
		f, cut = f.cutTo(maxLines), true
	}
	if leftOut {
		f.note(picturesLeftOut, width)
	}
	if nested {
		f.note(tooNested, width)
	}
	if cut {
		f.note(tooLong, width)
	}
	return Doc{Lines: f.lines, Images: f.images, Remote: remote, Web: len(remote) > 0 || web, Misleading: misleading}
}

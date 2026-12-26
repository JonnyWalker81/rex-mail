package main

import (
	"fmt"

	"rex-mail/internal/rexplugin"
	"rex-mail/internal/term"
)

// The test picture fills this many cells, or fewer on a small screen.
const (
	pictureColumns = 16
	pictureRows    = 4
)

// inboxFrame is the placeholder that the inbox shows until there is mail code.
func inboxFrame(s rexplugin.Screen) []byte {
	size := s.Size
	lines := []term.Line{
		{Style: term.Inverse, Text: " rex-mail  |  " + s.Flavor + " "},
		{Style: term.Plain, Text: ""},
		{Style: term.Bold, Text: "No mail yet."},
		{Style: term.Cyan, Text: "This block is drawn by an external Go plugin."},
		{Style: term.Dim, Text: fmt.Sprintf("size: %dx%d cells, %dx%d px per cell",
			size.Columns, size.Rows, size.CellWidth, size.CellHeight)},
	}
	out := term.Paint(size.Columns, size.Rows, lines)

	picture := term.Image{ID: 1, PNG: testPNG(), Row: len(lines) + 2, Column: 1}
	picture.Columns = min(pictureColumns, size.Columns)
	picture.Rows = min(pictureRows, size.Rows-picture.Row+1)
	if picture.Columns > 0 && picture.Rows > 0 {
		out = append(out, term.PaintImage(picture)...)
	}
	return out
}

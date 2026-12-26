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

// inboxFrame is the placeholder that the inbox shows until there is mail code:
// its cells, and the upload of the picture that some of them show.
func inboxFrame(flavor string, size rexplugin.Size) (*term.Screen, []byte) {
	screen := term.NewScreen(term.Size{Columns: size.Columns, Rows: size.Rows})
	lines := []term.Span{
		{Style: term.Style{Inverse: true}, Text: " rex-mail  |  " + flavor + " "},
		{},
		{Style: term.Style{Bold: true}, Text: "No mail yet."},
		{Style: term.Style{FG: term.Palette(6)}, Text: "This block is drawn by an external Go plugin."},
		{Style: term.Style{Dim: true}, Text: fmt.Sprintf("size: %dx%d cells, %dx%d px per cell",
			size.Columns, size.Rows, size.CellWidth, size.CellHeight)},
	}
	for y, line := range lines {
		screen.All().Print(0, y, line)
	}

	top := len(lines) + 1
	picture := term.Image{ID: 1, PNG: testPNG(), Columns: min(pictureColumns, size.Columns), Rows: min(pictureRows, size.Rows-top)}
	if picture.Columns <= 0 || picture.Rows <= 0 {
		return screen, nil
	}
	screen.All().Image(0, top, picture)
	return screen, picture.Upload()
}

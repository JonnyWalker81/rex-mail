package main

import (
	"fmt"

	"rex-mail/internal/rexplugin"
	"rex-mail/internal/term"
)

// inboxFrame is the placeholder that the inbox shows until there is mail code.
func inboxFrame(s rexplugin.Screen) []byte {
	size := s.Size
	return term.Paint(size.Columns, size.Rows, []term.Line{
		{Style: term.Inverse, Text: " rex-mail  |  " + s.Flavor + " "},
		{Style: term.Plain, Text: ""},
		{Style: term.Bold, Text: "No mail yet."},
		{Style: term.Cyan, Text: "This block is drawn by an external Go plugin."},
		{Style: term.Dim, Text: fmt.Sprintf("size: %dx%d cells, %dx%d px per cell",
			size.Columns, size.Rows, size.CellWidth, size.CellHeight)},
	})
}

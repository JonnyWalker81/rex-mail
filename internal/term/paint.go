// Package term builds the VT bytes that rex-mail draws with.
package term

import (
	"bytes"
	"fmt"
)

// SGR styles.
const (
	Plain   = ""
	Bold    = "1"
	Dim     = "2"
	Inverse = "7"
	Cyan    = "36"
)

// Line is one row of text in one style. Text must be ASCII, which makes one
// byte one column.
type Line struct {
	Style string
	Text  string
}

// Paint returns the bytes that clear a columns by rows screen and write lines
// from the top. Lines are cut so that the screen never wraps or scrolls.
func Paint(columns, rows int, lines []Line) []byte {
	var b bytes.Buffer
	// Hide the cursor, reset the style, clear the screen.
	b.WriteString("\x1b[?25l\x1b[0m\x1b[2J")
	for i, line := range lines[:min(len(lines), max(rows, 0))] {
		text := line.Text[:min(len(line.Text), max(columns, 0))]
		fmt.Fprintf(&b, "\x1b[%d;1H\x1b[%sm%s\x1b[0m", i+1, line.Style, text)
	}
	return b.Bytes()
}

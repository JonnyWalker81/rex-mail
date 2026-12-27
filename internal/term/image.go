package term

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"slices"
)

// Images use the Kitty graphics protocol with Unicode placeholders: the PNG is
// stored as a virtual placement, and ordinary text cells show the parts of it.
// A cell names the image by its foreground colour and its row by a diacritic.

const (
	placeholder = '\U0010EEEE'
	chunkSize   = 4096 // the protocol's limit for one escape sequence
)

// Image is a PNG and the size of the cells that show it.
type Image struct {
	ID            uint32 // 1 to 0xFFFFFF, unique within one terminal
	PNG           []byte
	Columns, Rows int
}

// Upload returns the bytes that give img to the terminal. The terminal answers
// on its input with "ESC _ G i=<ID>;OK" or an error.
func (img Image) Upload() []byte {
	var b bytes.Buffer
	data := base64.StdEncoding.EncodeToString(img.PNG)
	// a=T,U=1: transmit and make a virtual placement. f=100: the data is PNG.
	keys := fmt.Sprintf("a=T,U=1,f=100,i=%d,c=%d,r=%d,", img.ID, img.Columns, img.Rows)
	for {
		chunk := data[:min(len(data), chunkSize)]
		data = data[len(chunk):]
		more := 0
		if data != "" {
			more = 1
		}
		fmt.Fprintf(&b, "\x1b_G%sm=%d;%s\x1b\\", keys, more, chunk)
		if more == 0 {
			return b.Bytes()
		}
		keys = ""
	}
}

// remove returns the bytes that make the terminal forget the image id and free
// what it stored of it.
func remove(id uint32) []byte {
	return fmt.Appendf(nil, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
}

// Hold says that the terminal is to store img as long as this screen is shown,
// whether or not cells of it are on the screen.
func (s *Screen) Hold(img Image) {
	if !slices.ContainsFunc(s.images, func(held Image) bool { return held.ID == img.ID }) {
		s.images = append(s.images, img)
	}
}

// Image draws the cells that show img, with its top left at x, y, and holds it.
// Each cell names its own row and column, so that what covers part of an image
// leaves the rest of it as it was.
func (r Region) Image(x, y int, img Image) {
	r.s.Hold(img)
	span := Span{Style: Style{FG: RGB(byte(img.ID>>16), byte(img.ID>>8), byte(img.ID))}}
	for row := max(-y, 0); row < min(img.Rows, r.h-y, len(rowColumnMarks)); row++ {
		for column := max(-x, 0); column < min(img.Columns, r.w-x, len(rowColumnMarks)); column++ {
			g := string([]rune{placeholder, rowColumnMarks[row], rowColumnMarks[column]})
			r.s.canvas.SetCell(r.x+x+column, r.y+y+row, span.cell(g, 1))
		}
	}
}

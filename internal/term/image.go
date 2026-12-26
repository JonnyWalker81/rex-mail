package term

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
)

// Images use the Kitty graphics protocol with Unicode placeholders: the PNG is
// stored as a virtual placement, and ordinary text cells show the parts of it.
// A cell names the image by its foreground colour and its row by a diacritic.

const (
	placeholder = '\U0010EEEE'
	chunkSize   = 4096 // the protocol's limit for one escape sequence
)

// rowColumnMarks[n] is the combining mark that means row or column n. From
// kitty's gen/rowcolumn-diacritics.txt.
var rowColumnMarks = [...]rune{
	0x0305, 0x030D, 0x030E, 0x0310, 0x0312, 0x033D, 0x033E, 0x033F,
	0x0346, 0x034A, 0x034B, 0x034C, 0x0350, 0x0351, 0x0352, 0x0357,
	0x035B, 0x0363, 0x0364, 0x0365, 0x0366, 0x0367, 0x0368, 0x0369,
	0x036A, 0x036B, 0x036C, 0x036D, 0x036E, 0x036F, 0x0483, 0x0484,
}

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

// Image draws the cells that show img, with its top left at x, y. Rows beyond
// the diacritic table are left out.
func (r Region) Image(x, y int, img Image) {
	style := Style{FG: RGB(byte(img.ID>>16), byte(img.ID>>8), byte(img.ID))}
	for row := range min(img.Rows, len(rowColumnMarks)) {
		// The first cell gives the row and column 0; the rest follow from it.
		cells := Span{Style: style, Text: string([]rune{placeholder, rowColumnMarks[row], rowColumnMarks[0]}) +
			strings.Repeat(string(placeholder), max(img.Columns-1, 0))}
		r.Print(x, y+row, cells)
	}
}

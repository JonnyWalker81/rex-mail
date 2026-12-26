package term

import (
	"bytes"
	"encoding/base64"
	"fmt"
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

// Image is a PNG and the rectangle of cells that it fills. Row and Column are
// counted from 1.
type Image struct {
	ID            uint32 // 1 to 0xFFFFFF, unique within one terminal
	PNG           []byte
	Row, Column   int
	Columns, Rows int
}

// PaintImage returns the bytes that upload img and draw its cells. The terminal
// answers the upload on its input with "ESC _ G i=<ID>;OK" or an error. Rows
// beyond the diacritic table are left out.
func PaintImage(img Image) []byte {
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
			break
		}
		keys = ""
	}
	for row := range min(img.Rows, len(rowColumnMarks)) {
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[38;2;%d;%d;%dm",
			img.Row+row, img.Column, byte(img.ID>>16), byte(img.ID>>8), byte(img.ID))
		// The first cell gives the row and column 0; the rest follow from it.
		b.WriteRune(placeholder)
		b.WriteRune(rowColumnMarks[row])
		b.WriteRune(rowColumnMarks[0])
		for range img.Columns - 1 {
			b.WriteRune(placeholder)
		}
		b.WriteString("\x1b[0m")
	}
	return b.Bytes()
}

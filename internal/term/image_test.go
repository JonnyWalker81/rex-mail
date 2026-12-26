package term

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
)

var graphics = regexp.MustCompile("\x1b_G([^;]*);([^\x1b]*)\x1b\\\\")

func TestPaintImageSendsTheWholePNGInChunks(t *testing.T) {
	data := bytes.Repeat([]byte("not really a png"), 400) // three chunks of base64
	out := string(PaintImage(Image{ID: 7, PNG: data, Row: 1, Column: 1, Columns: 2, Rows: 1}))

	var keys []string
	var payload strings.Builder
	for _, m := range graphics.FindAllStringSubmatch(out, -1) {
		keys = append(keys, m[1])
		if len(m[2]) > 4096 {
			t.Errorf("chunk of %d bytes", len(m[2]))
		}
		payload.WriteString(m[2])
	}
	want := []string{"a=T,U=1,f=100,i=7,c=2,r=1,m=1", "m=1", "m=0"}
	if strings.Join(keys, " ") != strings.Join(want, " ") {
		t.Errorf("keys %q, want %q", keys, want)
	}
	if got, err := base64.StdEncoding.DecodeString(payload.String()); err != nil || !bytes.Equal(got, data) {
		t.Errorf("chunks do not join to the image: %v", err)
	}
}

func TestPaintImageDrawsOnePlaceholderCellPerCell(t *testing.T) {
	out := string(PaintImage(Image{ID: 0x010203, PNG: []byte("x"), Row: 3, Column: 5, Columns: 3, Rows: 2}))
	cells := graphics.ReplaceAllString(out, "")
	// The colour is the image id; the marks are row 0 or 1, then column 0.
	want := "\x1b[3;5H\x1b[38;2;1;2;3m\U0010EEEE\u0305\u0305\U0010EEEE\U0010EEEE\x1b[0m" +
		"\x1b[4;5H\x1b[38;2;1;2;3m\U0010EEEE\u030D\u0305\U0010EEEE\U0010EEEE\x1b[0m"
	if cells != want {
		t.Errorf("cells\n got %q\nwant %q", cells, want)
	}
}

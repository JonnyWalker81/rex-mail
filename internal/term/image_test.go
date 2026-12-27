package term

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var graphics = regexp.MustCompile("\x1b_G([^;]*);([^\x1b]*)\x1b\\\\")

func TestUploadSendsTheWholePNGInChunks(t *testing.T) {
	data := bytes.Repeat([]byte("not really a png"), 400) // three chunks of base64
	out := string(Image{ID: 7, PNG: data, Columns: 2, Rows: 1}.Upload())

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

func TestImageIsDrawnAsOnePlaceholderCellPerCell(t *testing.T) {
	s := NewScreen(Size{Columns: 10, Rows: 4})
	s.All().Image(4, 2, Image{ID: 0x010203, Columns: 3, Rows: 2})
	var r Renderer
	out := string(r.Render(s))
	// The colour is the image id; the marks are the row and then the column.
	for _, want := range []string{
		"\x1b[3;5H\x1b[0m\x1b[38;2;1;2;3m\U0010EEEE\u0305\u0305\U0010EEEE\u0305\u030D\U0010EEEE\u0305\u030E",
		"\x1b[4;5H\U0010EEEE\u030D\u0305\U0010EEEE\u030D\u030D\U0010EEEE\u030D\u030E",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("%q lacks %q", out, want)
		}
	}
}

func TestWhatCoversAnImageLeavesTheRestOfIt(t *testing.T) {
	s := NewScreen(Size{Columns: 6, Rows: 1})
	s.All().Image(0, 0, Image{ID: 1, Columns: 6, Rows: 1})
	s.All().Print(1, 0, Span{Text: "box"})
	if got := s.Cell(4, 0).Content; got != "\U0010EEEE\u0305\u0312" {
		t.Errorf("the cell after the box is %q, want column 4 of row 0", got)
	}
}

func TestAnImageCanBeAsWideAsItsMarksReach(t *testing.T) {
	s := NewScreen(Size{Columns: 400, Rows: 1})
	s.All().Image(0, 0, Image{ID: 1, Columns: 400, Rows: 1})
	for x := range 297 {
		if g := s.Cell(x, 0).Content; Width(g) != 0 || len([]rune(g)) != 3 {
			t.Fatalf("cell %d is %q", x, g)
		}
	}
	if got := s.Cell(297, 0).Content; got != " " {
		t.Errorf("cell 297 is %q, past the last mark", got)
	}
}

func TestTextCannotShowAnImage(t *testing.T) {
	s := NewScreen(Size{Columns: 6, Rows: 1})
	s.All().Print(0, 0, Span{Text: "a\U0010EEEE\u0305\u0305b", Style: Style{FG: Palette(1)}})
	if got := s.Text(); got != "ab\n" {
		t.Errorf("screen is %q", got)
	}
}

func TestTheTerminalStoresTheImagesOfTheScreen(t *testing.T) {
	first, second := Image{ID: 1, PNG: []byte("one"), Columns: 1, Rows: 1}, Image{ID: 2, PNG: []byte("two"), Columns: 1, Rows: 1}
	screen := func(text string, images ...Image) *Screen {
		s := NewScreen(Size{Columns: 4, Rows: 1})
		s.All().Print(0, 0, Span{Text: text})
		for _, img := range images {
			s.Hold(img)
		}
		return s
	}
	var r Renderer
	sent := func(s *Screen) string {
		var out []string
		for _, m := range graphics.FindAllStringSubmatch(string(r.Render(s)), -1) {
			out = append(out, strings.SplitN(m[1], ",c=", 2)[0])
		}
		return strings.Join(out, " ")
	}
	remove := regexp.MustCompile("\x1b_Ga=d,d=I,i=(\\d+),q=2\x1b\\\\")
	removed := func(s *Screen) []string {
		var ids []string
		for _, m := range remove.FindAllStringSubmatch(string(r.Render(s)), -1) {
			ids = append(ids, m[1])
		}
		return ids
	}

	if got := sent(screen("a", first)); got != "a=T,U=1,f=100,i=1" {
		t.Errorf("first screen sends %q", got)
	}
	if out := r.Render(screen("a", first)); out != nil {
		t.Errorf("the same screen renders %q", out)
	}
	if got := sent(screen("a", first, second)); got != "a=T,U=1,f=100,i=2" {
		t.Errorf("one image more sends %q", got)
	}
	if got := removed(screen("a", second)); !slices.Equal(got, []string{"1"}) {
		t.Errorf("one image fewer removes %v", got)
	}
	r.Reset()
	if got := sent(screen("a", second)); got != "a=T,U=1,f=100,i=2" {
		t.Errorf("a new terminal is sent %q", got)
	}
	r.Reset()
	if got := removed(screen("a")); !slices.Equal(got, []string{"2"}) {
		t.Errorf("after a reset, an image that is gone removes %v", got)
	}
}

func TestShrink(t *testing.T) {
	// The left half red and the right half blue, 40x20.
	src := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			c := color.NRGBA{R: 255, A: 255}
			if x >= 20 {
				c = color.NRGBA{B: 255, A: 255}
			}
			src.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, src); err != nil {
		t.Fatal(err)
	}
	small, err := png.Decode(bytes.NewReader(Shrink(b.Bytes(), image.Pt(10, 10))[0]))
	if err != nil {
		t.Fatal(err)
	}
	if size := small.Bounds().Size(); size != image.Pt(10, 5) {
		t.Fatalf("size is %v, want 10x5", size)
	}
	for x, want := range map[int]color.NRGBA{4: {R: 255, A: 255}, 5: {B: 255, A: 255}} {
		if got := color.NRGBAModel.Convert(small.At(x, 2)); got != want {
			t.Errorf("pixel %d is %v, want %v", x, got, want)
		}
	}
	if got := Shrink(b.Bytes(), image.Pt(40, 20))[0]; !bytes.Equal(got, b.Bytes()) {
		t.Error("an image that fits was changed")
	}
}

func TestShrinkDoesNotDecodeAHugeImage(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8192, 8192))); err != nil {
		t.Fatal(err)
	}
	if got := Shrink(b.Bytes(), image.Pt(10, 10))[0]; !bytes.Equal(got, b.Bytes()) {
		t.Error("an image of 64 million pixels was decoded")
	}
}

func TestSlice(t *testing.T) {
	// 25x1005 pixels, one column of red in every 10th row.
	src := image.NewNRGBA(image.Rect(0, 0, 25, 1005))
	for y := 0; y < 1005; y += 10 {
		src.SetNRGBA(0, y, color.NRGBA{R: 255, A: 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, src); err != nil {
		t.Fatal(err)
	}
	images, err := Slice(b.Bytes(), CellSize{Width: 10, Height: 20})
	if err != nil {
		t.Fatal(err)
	}
	// 3 columns and 51 rows of cells, in bands of 32 rows.
	var sizes []string
	var bands []image.Image
	for _, img := range images {
		band, err := png.Decode(bytes.NewReader(img.PNG))
		if err != nil {
			t.Fatal(err)
		}
		bands = append(bands, band)
		sizes = append(sizes, fmt.Sprintf("%dx%d cells of %v", img.Columns, img.Rows, band.Bounds().Size()))
	}
	if want := []string{"3x32 cells of (30,640)", "3x19 cells of (30,380)"}; !slices.Equal(sizes, want) {
		t.Fatalf("bands are %v, want %v", sizes, want)
	}
	// Row 640 of the picture starts the second band, and row 1000 is in it.
	for _, y := range []int{0, 360} {
		if r, _, _, a := bands[1].At(0, y).RGBA(); r != 0xffff || a != 0xffff {
			t.Errorf("row %d of the second band is not red", y)
		}
	}
	if _, _, _, a := bands[1].At(29, 379).RGBA(); a != 0 {
		t.Error("the padding is not clear")
	}
}

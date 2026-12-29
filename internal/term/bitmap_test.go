package term

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

var cellSize = CellSize{Width: 8, Height: 16}

// speckled is a picture whose every pixel differs from those around it, and
// which has none of the colours of a ring.
func speckled(width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 7), uint8(y * 5), uint8(x + y), 0xFF})
		}
	}
	return img
}

// overlaid is the picture as the bands show it with the marks over them.
func overlaid(t *testing.T, picture *image.RGBA, marks []Placed) *image.RGBA {
	t.Helper()
	out := image.NewRGBA(picture.Rect)
	copy(out.Pix, picture.Pix)
	for _, p := range marks {
		img, err := png.Decode(bytes.NewReader(p.Image.PNG))
		if err != nil {
			t.Fatal(err)
		}
		size := image.Pt(p.Image.Columns*cellSize.Width, p.Image.Rows*cellSize.Height)
		if img.Bounds().Size() != size {
			t.Fatalf("an image of %v in %dx%d cells", img.Bounds().Size(), p.Image.Columns, p.Image.Rows)
		}
		for y := range size.Y {
			for x := range size.X {
				out.Set(p.Column*cellSize.Width+x, p.Line*cellSize.Height+y, img.At(x, y))
			}
		}
	}
	return out
}

// ringed checks that got is picture with a ring round each area, one pixel of
// white in two of colour, and nothing else changed.
func ringed(t *testing.T, picture, got *image.RGBA, areas ...image.Rectangle) {
	t.Helper()
	white := color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}
	strong := ringOuter.C.(color.RGBA)
	for y := range picture.Rect.Dy() {
		for x := range picture.Rect.Dx() {
			want := picture.RGBAAt(x, y)
			at := image.Pt(x, y)
			within := func(by int) bool {
				for _, a := range areas {
					if at.In(a.Inset(-by)) {
						return true
					}
				}
				return false
			}
			switch {
			case within(0):
			case within(1):
				want = white
			case within(3):
				want = strong
			}
			if got.RGBAAt(x, y) != want {
				t.Fatalf("pixel %d,%d is %v, want %v", x, y, got.RGBAAt(x, y), want)
			}
		}
	}
}

func sliced(t *testing.T, picture *image.RGBA) []Image {
	t.Helper()
	data, err := encodePNG(picture)
	if err != nil {
		t.Fatal(err)
	}
	bands, err := Slice(data, cellSize)
	if err != nil {
		t.Fatal(err)
	}
	return bands
}

func TestMarkRingsAnAreaAndLeavesTheRest(t *testing.T) {
	picture := speckled(160, 96)
	// The second shares cells with the first.
	areas := []image.Rectangle{image.Rect(20, 20, 60, 30), image.Rect(8, 33, 30, 44)}
	marks := Mark(sliced(t, picture), cellSize, areas)
	ringed(t, picture, overlaid(t, picture, marks), areas...)
	// Only the cells around the areas are sent.
	for _, p := range marks {
		if p.Image.Columns > 7 || p.Image.Rows > 2 {
			t.Errorf("an image of %dx%d cells at %d,%d", p.Image.Columns, p.Image.Rows, p.Column, p.Line)
		}
	}
}

func TestMarkCrossesTheEdgeOfABand(t *testing.T) {
	edge := bandRows * cellSize.Height
	picture := speckled(80, edge+64)
	area := image.Rect(10, edge-5, 50, edge+7)
	marks := Mark(sliced(t, picture), cellSize, []image.Rectangle{area})
	ringed(t, picture, overlaid(t, picture, marks), area)
	if len(marks) != 2 || marks[0].Line != bandRows-1 || marks[1].Line != bandRows {
		t.Errorf("marks are %v", len(marks))
	}
}

func TestMarkOfABandThatCannotBeRead(t *testing.T) {
	broken := []Image{{PNG: []byte("png"), Columns: 4, Rows: 4}}
	if marks := Mark(broken, cellSize, []image.Rectangle{image.Rect(0, 0, 8, 8)}); marks != nil {
		t.Errorf("marks are %v", marks)
	}
}

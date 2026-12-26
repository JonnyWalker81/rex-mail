package term

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"slices"
)

// MaxPixels is the size of the largest picture that is decoded.
const MaxPixels = 1 << 24

// Shrink returns the PNG data once for each box of pixels, scaled down, keeping
// its shape, to fit in it, so that no more is sent to the terminal than it can
// show. The PNG is decoded once. It is returned as it is for a box that it fits
// already, and for every box if it cannot be read or is larger than MaxPixels.
func Shrink(data []byte, boxes ...image.Point) [][]byte {
	out := slices.Repeat([][]byte{data}, len(boxes))
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > MaxPixels/config.Height {
		return out
	}
	sizes := make([]image.Point, len(boxes)) // zero where nothing is to be done
	var largest image.Point
	for i, box := range boxes {
		width, height := box.X, box.Y
		if width < 1 || height < 1 || config.Width <= width && config.Height <= height {
			continue
		}
		if config.Width*height > config.Height*width {
			height = max(config.Height*width/config.Width, 1)
		} else {
			width = max(config.Width*height/config.Height, 1)
		}
		sizes[i] = image.Pt(width, height)
		largest = image.Pt(max(largest.X, width), max(largest.Y, height))
	}
	if largest == (image.Point{}) {
		return out
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return out
	}
	// Averaging the whole picture for every box would take as long as there are
	// boxes, so the smaller ones are made from the largest.
	base := average(rgba(decoded), largest.X, largest.Y)
	made := map[image.Point][]byte{}
	for i, size := range sizes {
		if size == (image.Point{}) {
			continue
		}
		if made[size] == nil {
			scaled := base
			if size != largest {
				scaled = average(base, size.X, size.Y)
			}
			if made[size], err = encodePNG(scaled); err != nil {
				made[size] = data
			}
		}
		out[i] = made[size]
	}
	return out
}

// rgba is img with its top left at 0, 0 and its colours multiplied by alpha.
func rgba(img image.Image) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: img.Bounds().Size()})
	draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)
	return out
}

// average scales src down: each pixel is the mean of those that it covers.
func average(src *image.RGBA, width, height int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		top, bottom := y*src.Rect.Dy()/height, (y+1)*src.Rect.Dy()/height
		for x := range width {
			left, right := x*src.Rect.Dx()/width, (x+1)*src.Rect.Dx()/width
			var sum [4]int
			for sy := top; sy < bottom; sy++ {
				row := src.Pix[sy*src.Stride:]
				for i := left * 4; i < right*4; i++ {
					sum[i%4] += int(row[i])
				}
			}
			n := (bottom - top) * (right - left)
			for c, total := range sum {
				out.Pix[y*out.Stride+x*4+c] = uint8(total / n)
			}
		}
	}
	return out
}

func encodePNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img)
	return b.Bytes(), err
}

// bandRows is how many rows of cells each image that Slice returns covers.
const bandRows = 32

// Slice cuts a PNG of any height into images to show one under another at its
// own size, one image pixel for each pixel of the screen. Their IDs are not
// set.
func Slice(data []byte, cell CellSize) ([]Image, error) {
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	src := rgba(decoded)
	columns := min((src.Rect.Dx()+cell.Width-1)/cell.Width, len(rowColumnMarks))
	rows := (src.Rect.Dy() + cell.Height - 1) / cell.Height

	var images []Image
	for top := 0; top < rows; top += bandRows {
		band := image.NewRGBA(image.Rect(0, 0, columns*cell.Width, min(bandRows, rows-top)*cell.Height))
		draw.Draw(band, band.Rect, src, image.Pt(0, top*cell.Height), draw.Src)
		encoded, err := encodePNG(band)
		if err != nil {
			return nil, err
		}
		images = append(images, Image{PNG: encoded, Columns: columns, Rows: band.Rect.Dy() / cell.Height})
	}
	return images, nil
}

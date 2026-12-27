package render

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"rex-mail/internal/term"
)

// ImageRef is an image in a Doc.
//
// With Data set, it is to be drawn: Lines Line to Line+Rows-1 leave room for it
// at Column. Without Data, the text at Line and Column is its placeholder.
type ImageRef struct {
	Line, Column  int
	CID           string // the Content-ID, for an image the message carries
	URL           string // the address, for a remote image
	Alt           string
	Link          string // where a click on the image goes
	Data          []byte // a PNG
	Width, Height int    // natural size in pixels, 0 if unknown
	Columns, Rows int    // the suggested cell box, 0 if unknown
}

const (
	// A terminal cell is taken to be this many image pixels.
	cellWidth, cellHeight = 8, 16
	// term can address no more rows of one image than this.
	maxImageRows = 32
	maxAltWidth  = 60
	// Of one message no more pictures are shown than this, and no more pixels
	// are decoded for them.
	maxPictures    = 100
	maxTotalPixels = 1 << 27
)

func (w *walker) image(n *html.Node, css map[string]string, st state, b *builder) {
	width, widthSet := pixels(css["width"], attr(n, "width"))
	height, heightSet := pixels(css["height"], attr(n, "height"))
	if widthSet && width <= 1 || heightSet && height <= 1 { // tracking pixels and spacers
		return
	}

	alt, hasAlt := "", false
	for _, a := range n.Attr {
		if a.Key == "alt" {
			alt, hasAlt = strings.TrimSpace(term.Clean(a.Val, 0)), true
		}
	}
	ref := ImageRef{Alt: alt, Link: st.link}
	var data []byte
	src := strings.TrimSpace(attr(n, "src"))
	if strings.HasPrefix(src, "//") {
		src = "https:" + src
	}
	switch scheme, rest, _ := strings.Cut(src, ":"); strings.ToLower(scheme) {
	case "cid":
		ref.CID = term.Clean(rest, 0)
		data = w.inline[rest]
	case "data":
		if _, encoded, ok := strings.Cut(rest, ";base64,"); ok {
			data, _ = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded), ""))
		}
	default:
		ref.URL = safeURL(src)
		if strings.HasPrefix(ref.URL, "http:") || strings.HasPrefix(ref.URL, "https:") {
			if !w.listed[ref.URL] {
				w.listed[ref.URL] = true
				w.wanted = append(w.wanted, ref.URL)
			}
			data = w.remote[ref.URL]
		}
	}

	seen := w.look(src, data)
	if seen.readable {
		if seen.size.X <= 1 && seen.size.Y <= 1 {
			return
		}
		ref.Width, ref.Height = seen.size.X, seen.size.Y
	}
	shownWidth, shownHeight := scaled(width, height, ref.Width, ref.Height)
	if png := w.show(seen, data); png != nil {
		ref.Data = png
		b.add(&picture{ref: ref, width: shownWidth, height: shownHeight})
		if st.refused != "" {
			w.add(b, st, run{text: arrow(st.refused), style: term.Style{Dim: true}})
		}
		return
	}
	if hasAlt && alt == "" && st.link == "" { // decoration
		return
	}
	if shownWidth > 0 && shownHeight > 0 {
		ref.Columns, ref.Rows = box(shownWidth, shownHeight, math.MaxInt)
	}
	text := "[image]"
	if alt != "" {
		text = "[image: " + term.Truncate(alt, maxAltWidth) + "]"
	}
	w.add(b, st, run{text: text, style: st.style(), link: st.link, refused: st.refused, img: &ref})
}

// pixels reads an image's width or height from its style or attribute.
// Percentages and other units count as not set.
func pixels(css, attribute string) (int, bool) {
	for _, value := range []string{css, attribute} {
		if v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "px"), 64); err == nil {
			return int(min(max(v, 0), 1<<16)), true
		}
	}
	return 0, false
}

// scaled is the size to show an image at, from the sizes asked for and its own.
// A size that is not asked for follows the other one.
func scaled(width, height, naturalWidth, naturalHeight int) (int, int) {
	switch {
	case width == 0 && height == 0:
		return naturalWidth, naturalHeight
	case height == 0 && naturalWidth > 0:
		height = width * naturalHeight / naturalWidth
	case width == 0 && naturalHeight > 0:
		width = height * naturalWidth / naturalHeight
	}
	return width, height
}

// box is the cells that an image of width by height pixels fills, at most
// columns wide, keeping its shape.
func box(width, height, columns int) (int, int) {
	columns = min(columns, (width+cellWidth-1)/cellWidth)
	shape := float64(height) / float64(width) * cellWidth / cellHeight // rows per column
	rows := max(int(math.Round(float64(columns)*shape)), 1)
	if rows > maxImageRows {
		rows = maxImageRows
		columns = max(int(math.Round(maxImageRows/shape)), 1)
	}
	return columns, rows
}

// source is what has been found out about the picture at one address, however
// many times the message shows it.
type source struct {
	readable bool // a GIF, JPEG or PNG of a size that is decoded
	size     image.Point
	format   string
	png      []byte // once it is to be shown
}

func (w *walker) look(src string, data []byte) *source {
	if s, ok := w.sources[src]; ok {
		return s
	}
	s := &source{}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil && config.Width > 0 && config.Height > 0 && config.Width <= term.MaxPixels/config.Height {
		s.readable, s.size, s.format = true, image.Pt(config.Width, config.Height), format
	}
	w.sources[src] = s
	return s
}

// show is the PNG to draw s with, or nil if it is not to be drawn.
func (w *walker) show(s *source, data []byte) []byte {
	if !s.readable {
		return nil
	}
	pixels := 0
	if s.png == nil {
		pixels = s.size.X * s.size.Y
	}
	if w.pictures == maxPictures || w.pixels+pixels > maxTotalPixels {
		w.leftOut = true
		return nil
	}
	if s.png == nil {
		w.pixels += pixels
		if s.png = toPNG(data, s.format); s.png == nil {
			return nil
		}
	}
	w.pictures++
	return s.png
}

// toPNG returns data, a GIF, JPEG or PNG, as a PNG.
func toPNG(data []byte, format string) []byte {
	if format == "png" {
		return data
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, decoded); err != nil {
		return nil
	}
	return out.Bytes()
}

// picture is an image on lines of its own.
type picture struct {
	ref           ImageRef
	width, height int // pixels to show it at
}

func (p *picture) spaced() bool { return false }

func (p *picture) layout(_ context.Context, width int) fragment {
	ref := p.ref
	ref.Columns, ref.Rows = box(p.width, p.height, width)
	return fragment{lines: make([]Line, ref.Rows), images: []ImageRef{ref}}
}

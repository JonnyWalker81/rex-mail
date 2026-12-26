package render

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"rex-mail/internal/term"
)

// ImagePolicy says which images Text puts in a Doc as pictures.
type ImagePolicy uint8

const (
	ImagesInline ImagePolicy = iota // show the images that there is data for
	ImagesOff                       // show none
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
	// A larger image is not decoded.
	maxImagePixels = 1 << 24
	maxAltWidth    = 60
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
			alt, hasAlt = strings.TrimSpace(clean(a.Val)), true
		}
	}
	ref := ImageRef{Alt: alt, Link: st.link}
	var data []byte
	src := strings.TrimSpace(attr(n, "src"))
	switch scheme, rest, _ := strings.Cut(src, ":"); strings.ToLower(scheme) {
	case "cid":
		ref.CID = clean(rest)
		data = w.inline[rest]
	case "data":
		if _, encoded, ok := strings.Cut(rest, ";base64,"); ok {
			data, _ = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded), ""))
		}
	default:
		ref.URL = safeURL(src)
		if strings.HasPrefix(ref.URL, "http:") || strings.HasPrefix(ref.URL, "https:") {
			if !slices.Contains(w.wanted, ref.URL) {
				w.wanted = append(w.wanted, ref.URL)
			}
			data = w.remote[ref.URL]
		}
	}

	png, natural, ok := toPNG(data)
	if ok {
		if natural.X <= 1 && natural.Y <= 1 {
			return
		}
		ref.Width, ref.Height = natural.X, natural.Y
	}
	shownWidth, shownHeight := scaled(width, height, ref.Width, ref.Height)
	if ok && w.images == ImagesInline {
		ref.Data = png
		b.add(&picture{ref: ref, width: shownWidth, height: shownHeight})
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
	w.add(b, st, run{text: text, style: st.style(w.page), link: st.link, img: &ref})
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

// toPNG returns data as a PNG with its size, if it is a GIF, JPEG or PNG.
func toPNG(data []byte) ([]byte, image.Point, bool) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > maxImagePixels/config.Height {
		return nil, image.Point{}, false
	}
	size := image.Pt(config.Width, config.Height)
	if format == "png" {
		return data, size, true
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, image.Point{}, false
	}
	var out bytes.Buffer
	if err := png.Encode(&out, decoded); err != nil {
		return nil, image.Point{}, false
	}
	return out.Bytes(), size, true
}

// picture is an image on lines of its own.
type picture struct {
	ref           ImageRef
	width, height int // pixels to show it at
}

func (p *picture) spaced() bool { return false }

func (p *picture) layout(width int) fragment {
	ref := p.ref
	ref.Columns, ref.Rows = box(p.width, p.height, width)
	return fragment{lines: make([]Line, ref.Rows), images: []ImageRef{ref}}
}

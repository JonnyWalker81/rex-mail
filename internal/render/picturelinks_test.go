package render

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// pictureOf draws a page, and returns the picture and its links.
func pictureOf(t *testing.T, page string, inline map[string][]byte, opts RasterOptions) (image.Image, []PictureLink) {
	t.Helper()
	picture, err := browser(t).Rasterize(context.Background(), []byte(page), inline, opts)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(picture.PNG))
	if err != nil {
		t.Fatalf("not a PNG: %v", err)
	}
	return img, picture.Links
}

func urls(links []PictureLink) []string {
	var out []string
	for _, l := range links {
		out = append(out, l.URL)
	}
	return out
}

// colouredAt reports whether the middle of the top edge of area, just inside
// it, has the colour.
func colouredAt(img image.Image, area image.Rectangle, want color.NRGBA) bool {
	return color.NRGBAModel.Convert(img.At((area.Min.X+area.Max.X)/2, area.Min.Y+2)) == want
}

func TestRasterTellsWhereTheLinksAre(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	const page = `<body style="margin:0;font:16px/20px monospace">
		<p style="margin:0">Some words and <a href="https://example.com/wrapped">a link that is long enough to wrap onto a second line</a></p>
		<a href="https://example.org/button" style="display:block;width:120px;height:30px;background:#f00"><b>Button</b></a>
		<a href="https://example.net/image"><img src="cid:a" width="40" height="40"></a>
		<div style="height:0;overflow:hidden"><a href="https://example.com/clipped">clipped</a></div>
		<a href="https://example.com/invisible" style="visibility:hidden">invisible</a>
		<a href="https://example.com/none" style="display:none">none</a>
		<div style="position:relative;height:30px">
			<a href="https://example.com/covered" style="position:absolute;left:0;top:0;width:99px;height:30px">under</a>
			<a href="https://example.com/covering" style="position:absolute;left:0;top:0;width:99px;height:30px;background:#00f">over</a>
		</div>
		<a href="/relative">relative</a> <a href="javascript:alert(1)">script</a> <a href="http://127.0.0.1/x">loopback</a>
		<a href="mailto:ada@example.org">write</a> <a name="top">anchor</a>
		<div style="width:2000px;text-align:right"><a href="https://example.com/cut-off">cut off</a></div>`
	img, links := pictureOf(t, page, map[string][]byte{"a": solid(t, blue)}, RasterOptions{WidthPx: 300})
	want := []string{"https://example.com/wrapped", "https://example.org/button", "https://example.net/image",
		"https://example.com/covering", "mailto:ada@example.org"}
	if got := urls(links); !slices.Equal(got, want) {
		t.Fatalf("links are %q, want %q", got, want)
	}
	for _, l := range links {
		for i, a := range l.Areas {
			if a.Empty() || !a.In(img.Bounds()) {
				t.Errorf("%s has the area %v of a picture of %v", l.URL, a, img.Bounds())
			}
			if i > 0 && a.Min.Y < l.Areas[i-1].Min.Y {
				t.Errorf("%s: the areas are not from the top: %v", l.URL, l.Areas)
			}
		}
	}
	if wrapped := links[0].Areas; len(wrapped) < 2 || wrapped[len(wrapped)-1].Min.Y < wrapped[0].Min.Y+15 {
		t.Errorf("the wrapped link is at %v, want an area on each line", wrapped)
	}
	if button := links[1].Areas; len(button) != 1 || button[0].Dx() != 120 || button[0].Dy() != 30 || !colouredAt(img, button[0], red) {
		t.Errorf("the button is at %v", button)
	}
	// The link's own rectangle is a strip under the image.
	if at := links[2].Areas; !slices.ContainsFunc(at, func(a image.Rectangle) bool { return a.Dx() == 40 && a.Dy() == 40 && colouredAt(img, a, blue) }) {
		t.Errorf("the linked image is at %v", at)
	}
}

func TestRasterLinksAreInImagePixels(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	const page = `<body style="margin:0"><a href="https://example.com/" style="display:block;margin-left:10px;width:100px;height:20px;background:#f00">x</a>`
	_, links := pictureOf(t, page, nil, RasterOptions{WidthPx: 300, Scale: 2})
	want := []image.Rectangle{image.Rect(20, 0, 220, 40)}
	if len(links) != 1 || !slices.Equal(links[0].Areas, want) {
		t.Errorf("links are %v, want one at %v", links, want)
	}
}

func TestRasterFindsLinksInAHostileMessage(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	// The names take the place of methods of the document and of a form.
	page := `<body style="margin:0" onload="document.body.style.background='red'">
		<form name="querySelectorAll"></form><img name="elementFromPoint"><img name="querySelector">
		<script>document.body.style.background='red';parent.document.querySelector("pre").textContent='[{"href":"https://example.net/forged","rects":[[0,0,9,9]]}]'</script>
		<pre>[{"href":"https://example.net/forged","rects":[[0,0,9,9]]}]</pre>
		<a href="https://example.com/"><form><input name="getClientRects"><input name="querySelectorAll">in a form</form></a>
		<a href="https://example.org/` + strings.Repeat("a", 40000) + `">too long</a>`
	img, links := pictureOf(t, page, nil, RasterOptions{WidthPx: 300})
	if got := urls(links); !slices.Equal(got, []string{"https://example.com/"}) {
		t.Errorf("links are %q", got)
	}
	if shows(img, red) {
		t.Error("a script of the message ran")
	}
}

func TestRasterOfAPageWithoutLinks(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	if _, links := pictureOf(t, "<p>Nothing to follow.</p>", nil, RasterOptions{}); links != nil {
		t.Errorf("links are %v", links)
	}
}

func TestRasterLooksAtABoundedNumberOfLinks(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	page := `<body style="margin:0;font:8px/8px monospace">` + strings.Repeat(`<a href="https://example.com/">x</a> `, maxLinkRects+500)
	if _, links := pictureOf(t, page, nil, RasterOptions{WidthPx: 600}); len(links) != maxLinkRects {
		t.Errorf("%d links, want %d", len(links), maxLinkRects)
	}
}

func TestRasterFollowsLinksThatASlowImageMoves(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
		w.Write(solid(t, blue))
	}))
	defer server.Close()
	page := `<body style="margin:0"><img src="` + server.URL + `/slow.png" style="display:block"><a href="https://example.com/">below</a>`
	_, links := pictureOf(t, page, nil, RasterOptions{WidthPx: 300, AllowRemote: true, Proxy: openProxy(t)})
	if len(links) != 1 || links[0].Areas[0].Min.Y < 40 {
		t.Errorf("links are %v, want one below the image of 40 pixels", links)
	}
}

package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// pictureOf draws a page, and returns the picture and its links. A browser that
// gets stuck has a second try: Chrome did in CI, on a page that takes a second.
func pictureOf(t *testing.T, page string, inline map[string][]byte, opts RasterOptions) (image.Image, []PictureLink) {
	t.Helper()
	picture, err := browser(t).Rasterize(context.Background(), []byte(page), inline, opts)
	if errors.Is(err, context.DeadlineExceeded) {
		t.Logf("trying again: %v", err)
		picture, err = browser(t).Rasterize(context.Background(), []byte(page), inline, opts)
	}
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

func TestRasterTellsWhichWordsAreMisleading(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	page := `<body style="margin:0;font:12px/16px monospace">
		<a href="https://evil.example.net/plain">https://bank.example.org</a><br>
		<a href="https://evil.example.net/styled"><b>bank.</b><i>example.org</i></a><br>
		<a href="https://evil.example.net/hidden">bank.example.org<span style="display:none"> read more</span><span style="visibility:hidden">x</span></a><br>
		<a href="https://evil.example.net/card" style="display:block"><div>bank.example.org</div><div>Sign in</div></a>
		<svg width="300" height="20"><a href="https://evil.example.net/svg"><text y="14">bank.example.org</text></a></svg><br>
		<a href="https://example.com/honest">example.com</a><br>
		<a href="https://example.com/words">Read more</a><br>
		<a href="https://example.com/padded"><span style="white-space:pre-wrap">` + strings.Repeat(" ", maxLinkWords+100) + `</span>bank.example.org</a><br>
		<a href="https://example.com/image"><img src="cid:a" width="20" height="20" alt="bank.example.org"></a>`
	_, links := pictureOf(t, page, map[string][]byte{"a": solid(t, blue)}, RasterOptions{WidthPx: 600})
	got := map[string]bool{}
	for _, l := range links {
		got[l.URL] = l.Misleading
	}
	want := map[string]bool{
		"https://evil.example.net/plain": true, "https://evil.example.net/styled": true,
		"https://evil.example.net/hidden": true, "https://evil.example.net/card": true,
		"https://evil.example.net/svg": true, "https://example.com/padded": true,
		"https://example.com/honest": false, "https://example.com/words": false, "https://example.com/image": false,
	}
	if !maps.Equal(got, want) {
		t.Errorf("misleading are %v, want %v", got, want)
	}
}

func TestRasterLinksAreInImagePixels(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	const page = `<body style="margin:0;padding-top:10px"><a href="https://example.com/" style="display:block;margin-left:10px;width:100px;height:20px;background:#f00">x</a>`
	_, links := pictureOf(t, page, nil, RasterOptions{WidthPx: 300, Scale: 2})
	want := []image.Rectangle{image.Rect(20, 20, 220, 60)}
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
	page := `<body style="margin:0;font:8px/12px monospace">` + strings.Repeat(`<a href="https://example.com/">x</a> `, maxLinkRects+500)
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

func TestRasterLinksAreCutToWhatShows(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	const page = `<body style="margin:0">
		<a href="https://example.com/clipped" style="display:block;overflow:hidden;width:100px;height:40px"><b style="display:block;width:280px;height:120px">x</b></a>
		<a href="https://example.com/below" style="display:block;width:280px;height:40px">y</a>
		<div style="position:relative;height:40px"><a href="https://example.com/under" style="position:absolute;width:100px;height:40px;background:#f00"></a>
		<a href="https://example.com/over" style="position:absolute;width:80px;height:40px;background:#00f"></a></div>`
	_, links := pictureOf(t, page, nil, RasterOptions{WidthPx: 300})
	at := map[string]image.Rectangle{}
	for _, l := range links {
		for _, a := range l.Areas {
			at[l.URL] = at[l.URL].Union(a)
		}
	}
	// Tiles of the clipped element are 35 by 15 pixels.
	if a := at["https://example.com/clipped"]; a.Max.X > 118 || a.Max.Y > 48 || a.Dx() < 100 || a.Dy() < 40 {
		t.Errorf("the clipped link is at %v", a)
	}
	if a := at["https://example.com/under"]; a.Min.X < 70 || a.Max.X != 100 {
		t.Errorf("the link that shows from 80 to 100 is at %v", a)
	}
	if len(at) != 4 {
		t.Errorf("links are at %v", at)
	}
}

func TestRasterBoundsTheAreasOfALink(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	var page strings.Builder
	page.WriteString(`<body style="margin:0;height:400px"><a href="https://example.com/">`)
	for i := range maxLinkAreas + 1 {
		fmt.Fprintf(&page, `<b style="position:absolute;width:100px;height:100px;background:#f00;left:%dpx;top:%[1]dpx"></b>`, i)
	}
	_, links := pictureOf(t, page.String()+"</a>", nil, RasterOptions{WidthPx: 300})
	if len(links) != 1 || len(links[0].Areas) != 1 || links[0].Areas[0].Dx() < 100 {
		t.Errorf("links are %v, want one with one area", links)
	}
}

// Each of these takes the browser more than its 30 seconds if all of it is
// looked at.
func TestRasterDrawsAPageWhoseLinksTakeTooLongToFind(t *testing.T) {
	for name, page := range map[string]string{
		"nested links": strings.Repeat(`<a href="https://example.com/"><object>`, 200) + strings.Repeat("<i hidden></i>", 100000),
		"stacked elements": strings.Repeat(`<a href="https://example.com/">x</a> `, 2000) +
			strings.Repeat(`<p style="position:absolute;inset:0;margin:0;pointer-events:none"></p>`, 50000),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // each run of the browser has a profile of its own
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			if _, err := browser(t).Rasterize(ctx, []byte(page), nil, RasterOptions{WidthPx: 600}); err != nil {
				t.Error(err)
			}
		})
	}
}

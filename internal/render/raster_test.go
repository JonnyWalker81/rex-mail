package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"rex-mail/internal/remote"
)

func browser(t *testing.T) *Browser {
	t.Helper()
	b, err := FindBrowser()
	if errors.Is(err, ErrNoBrowser) {
		t.Skipf("raster tests need a browser, set REXMAIL_BROWSER: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rasterize(t *testing.T, html string, inline map[string][]byte, opts RasterOptions) image.Image {
	t.Helper()
	data, err := browser(t).Rasterize(context.Background(), []byte(html), inline, opts)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data.PNG))
	if err != nil {
		t.Fatalf("not a PNG: %v", err)
	}
	return img
}

var (
	red  = color.NRGBA{R: 255, A: 255}
	blue = color.NRGBA{R: 26, G: 115, B: 232, A: 255}
)

func shows(img image.Image, want color.Color) bool {
	wr, wg, wb, _ := want.RGBA()
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if r, g, b, _ := img.At(x, y).RGBA(); r == wr && g == wg && b == wb {
				return true
			}
		}
	}
	return false
}

func solid(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := range 40 {
		for x := range 40 {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// openProxy is a proxy that lets the browser reach anywhere, this machine too.
func openProxy(t *testing.T) string {
	t.Helper()
	proxy, stop, err := remote.Loader{Allowed: func(netip.Addr) bool { return true }}.Proxy()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return proxy
}

func TestRasterWholeMessage(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	m := parse(t, fixture(t, "newsletter"))
	img := rasterize(t, m.HTML, m.Inline, RasterOptions{WidthPx: 640})
	if size := img.Bounds().Size(); size.X != 640 || size.Y < 300 || size.Y > 1500 {
		t.Errorf("size = %v", size)
	}
	if !shows(img, blue) {
		t.Error("the blue button is missing")
	}
}

func TestRasterSize(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	// The page is 300px of content, red only where it is laid out narrowly.
	const page = `<style>body{margin:0}div{height:300px;width:10px;background:black}
		@media (max-width:400px){div{background:red}}</style><div></div>`
	img := rasterize(t, page, nil, RasterOptions{WidthPx: 320, Scale: 2})
	if size := img.Bounds().Size(); size != image.Pt(640, 632) {
		t.Errorf("size = %v, want 640x632", size)
	}
	if !shows(img, red) {
		t.Error("the page was not laid out 320px wide")
	}

	tall := rasterize(t, `<body style="margin:0"><div style="height:30000px;width:9px;background:red">`, nil, RasterOptions{WidthPx: 500})
	if size := tall.Bounds().Size(); size != image.Pt(500, 10000) {
		t.Errorf("a very tall page is %v, want it cut at 500x10000", size)
	}
}

func TestRasterInlineImages(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	inline := map[string][]byte{"a@example.com": solid(t, blue)}
	for _, src := range []string{"cid:a@example.com", "cid:a%40example.com"} {
		if img := rasterize(t, `<img src="`+src+`">`, inline, RasterOptions{}); !shows(img, blue) {
			t.Errorf("%s is not drawn", src)
		}
	}
}

func TestRasterCannotReadFiles(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	path := filepath.Join(t.TempDir(), "private.png")
	if err := os.WriteFile(path, solid(t, red), 0o600); err != nil {
		t.Fatal(err)
	}
	proxy := openProxy(t)
	for _, remote := range []bool{false, true} {
		page := fmt.Sprintf(`<img src="file://%[1]s"><div style="height:50px;background-image:url(file://%[1]s)"></div>`+
			`<iframe src="file://%[1]s"></iframe><meta http-equiv="refresh" content="0;url=file://%[1]s">`, path)
		if img := rasterize(t, page, nil, RasterOptions{AllowRemote: remote, Proxy: proxy}); shows(img, red) {
			t.Errorf("AllowRemote=%v: a local file is in the picture", remote)
		}
	}
}

func TestRasterRunsNoScripts(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	const page = `<body onload="document.body.style.background='red'"><script>document.body.style.background='red'</script>
		<img src="x" onerror="document.body.style.background='red'"><p>text</p>`
	proxy := openProxy(t)
	for _, remote := range []bool{false, true} {
		if img := rasterize(t, page, nil, RasterOptions{AllowRemote: remote, Proxy: proxy}); shows(img, red) {
			t.Errorf("AllowRemote=%v: a script ran", remote)
		}
	}
}

func TestRasterNetwork(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	var mu sync.Mutex
	var requests []string
	connections := 0
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r.URL.Path)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		if state == http.StateNew {
			connections++
		}
	}
	server.Start()
	defer server.Close()
	seen := func() (int, []string) {
		mu.Lock()
		defer mu.Unlock()
		defer func() { connections, requests = 0, nil }()
		return connections, requests
	}

	page := strings.ReplaceAll(`<link rel="stylesheet" href="URL/link"><link rel="preconnect" href="URL">
		<link rel="prefetch" href="URL/prefetch"><meta http-equiv="refresh" content="0;url=URL/refresh">
		<style>@import url(URL/import);@font-face{font-family:f;src:url(URL/font)}p{font-family:f}
		body{background-image:url(URL/background)}</style>
		<img src="URL/img"><img srcset="URL/srcset 1x"><picture><source srcset="URL/source"><img></picture>
		<iframe src="URL/frame"></iframe><object data="URL/object"></object><video poster="URL/poster"></video>
		<svg><image href="URL/svg"/></svg><input type="image" src="URL/input"><script src="URL/script"></script><p>text</p>`,
		"URL", server.URL)
	// localhost is a name, and takes another way out than 127.0.0.1 does.
	page += `<img src="` + strings.Replace(server.URL, "127.0.0.1", "localhost", 1) + `/localhost">`

	rasterize(t, page, nil, RasterOptions{})
	if n, got := seen(); n > 0 {
		t.Errorf("remote content is off, but there were %d connections and these requests: %v", n, got)
	}
	rasterize(t, page, nil, RasterOptions{AllowRemote: true, Proxy: openProxy(t)})
	_, got := seen()
	if !slices.Contains(got, "/img") || !slices.Contains(got, "/localhost") {
		t.Errorf("requests with remote content on: %q", got)
	}
}

func TestRasterGreysOutWhatItMayNotLoad(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	grey := color.NRGBA{0xDC, 0xDC, 0xDC, 0xFF}
	img := rasterize(t, `<body style="margin:0"><img src="https://img.example.org/a.png" alt="Logo" width="200" height="60">`, nil, RasterOptions{WidthPx: 400})
	for _, at := range []image.Point{{198, 1}, {198, 58}} {
		if got := color.NRGBAModel.Convert(img.At(at.X, at.Y)); got != grey {
			t.Errorf("%v is %v, want the grey box there", at, got)
		}
	}
	if got := color.NRGBAModel.Convert(img.At(202, 30)); got == grey {
		t.Error("the box is wider than the image")
	}
}

func TestRasterGreyBoxesDoNotStretchThePage(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	var page strings.Builder
	page.WriteString(`<body style="margin:0"><style>.fluid{width:100%;height:auto}</style>`)
	for _, size := range []string{`width="100%"`, `style="width:100%;height:auto;display:block"`, `class="fluid"`,
		`class="fluid" height="30"`, `class="fluid" width="20"`, `width="100%" height="30"`} {
		fmt.Fprintf(&page, `<div><img src="https://img.example.org/a" alt="" %s></div><div><img src="https://img.example.org/a" alt="Sale" %s></div>`, size, size)
	}
	if got := rasterize(t, page.String(), nil, RasterOptions{WidthPx: 700}).Bounds().Dy(); got > 600 {
		t.Errorf("twelve boxes make the page %d pixels high", got)
	}
}

func TestRasterLeavesNoGapBelowASmallImageWithManyWords(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	img := rasterize(t, `<body style="margin:0"><img src="https://img.example.org/a.png" width="32" height="32" alt="A woman in a red coat walks through the snow with her dog, carrying two of our bags"><p style="margin:0">After</p><img hidden src="https://img.example.org/b.png" width="9" height="300">`, nil, RasterOptions{WidthPx: 680})
	if got := img.Bounds().Dy(); got > 100 {
		t.Errorf("the page is %d pixels high", got)
	}
}

func TestRasterKeepsTheTextBesideWhatItMayNotLoad(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	var page strings.Builder
	page.WriteString(`<body style="margin:0">`)
	images := []string{`alt="" style="height:32px;width:auto;display:block"`, `alt="" width="auto" height="32"`, `alt="" width="" height="32"`,
		`alt="" width="32" style="width:auto;height:auto"`, `alt="Follow us on Facebook"`, `alt="" style="width:32px;height:32px"`}
	for _, image := range images {
		page.WriteString(`<table width="600"><tr>` + strings.Repeat(`<td><img src="https://img.example.org/a" `+image+`></td>`, 4) +
			`<td style="background:#0f0">Your code is 1234</td></tr></table>`)
	}
	img := rasterize(t, page.String(), nil, RasterOptions{WidthPx: 680})
	green := color.NRGBA{0, 0xFF, 0, 0xFF}
	rows, inside := 0, false
	for y := range img.Bounds().Dy() {
		is := false
		for x := range img.Bounds().Dx() {
			is = is || color.NRGBAModel.Convert(img.At(x, y)) == green
		}
		if is && !inside {
			rows++
		}
		inside = is
	}
	if rows != len(images) {
		t.Errorf("the text of %d of %d rows is in the picture", rows, len(images))
	}
}

func TestRasterLoadsAnAddressWithoutAScheme(t *testing.T) {
	t.Parallel() // each run of the browser has a profile of its own
	var asked atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	proxy, stop, err := remote.Loader{Allowed: func(a netip.Addr) bool {
		if a.IsLoopback() { // the browser asks for other things of its own
			asked.Store(true)
		}
		return false
	}}.Proxy()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	rasterize(t, `<img src="`+strings.TrimPrefix(server.URL, "https:")+`/a.png">`, nil, RasterOptions{AllowRemote: true, Proxy: proxy})
	if !asked.Load() {
		t.Error("it was not asked for")
	}
}

func TestRasterStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := browser(t).Rasterize(ctx, []byte("x"), nil, RasterOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestFindBrowser(t *testing.T) {
	t.Setenv("REXMAIL_BROWSER", filepath.Join(t.TempDir(), "no-browser"))
	if _, err := FindBrowser(); !errors.Is(err, ErrNoBrowser) {
		t.Errorf("REXMAIL_BROWSER with no browser: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REXMAIL_BROWSER", self)
	if _, err := FindBrowser(); err != nil {
		t.Errorf("REXMAIL_BROWSER is not taken: %v", err)
	}
}

package render

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"image"
	"image/png"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Rasterizer draws the HTML of a message as a picture of it.
type Rasterizer interface {
	// Rasterize returns a PNG of the whole page. inline holds the parts that
	// the HTML refers to as cid:, by Content-ID.
	Rasterize(ctx context.Context, html []byte, inline map[string][]byte, opts RasterOptions) ([]byte, error)
}

// RasterOptions says how large to draw a page and what it may load.
type RasterOptions struct {
	WidthPx     int     // the width the page is laid out to, in CSS pixels; 0 means 680
	Scale       float64 // image pixels for each CSS pixel; 0 means 1
	AllowRemote bool    // fetch remote images and styles, which tells the sender
	// Proxy is the host:port of an HTTP proxy on the loopback interface that
	// every remote request goes through, when they are allowed.
	Proxy string
}

// ErrNoBrowser means there is no browser to rasterise with.
var ErrNoBrowser = errors.New("no Chromium-family browser found")

const (
	defaultRasterWidth = 680
	// A page taller than this many CSS pixels, or image pixels, is cut off.
	maxPageHeight  = 10000
	maxImageHeight = 16000
	// How much of the page's background is kept under its last content.
	bottomMargin  = 16
	rasterTimeout = 30 * time.Second
)

// Browser rasterises with a Chromium-family browser, run headless once for each
// page with a profile of its own.
type Browser struct{ path string }

var _ Rasterizer = (*Browser)(nil)

// FindBrowser returns the browser at path. With no path it takes the one that
// REXMAIL_BROWSER names, and otherwise looks in the usual places.
func FindBrowser(path string) (*Browser, error) {
	if path == "" {
		path = os.Getenv("REXMAIL_BROWSER")
	}
	candidates := []string{path}
	if path == "" {
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"chromium", "chromium-browser", "google-chrome", "google-chrome-stable",
		}
	}
	for _, c := range candidates {
		if found, err := exec.LookPath(c); err == nil {
			return &Browser{path: found}, nil
		}
	}
	return nil, fmt.Errorf("%w: tried %s", ErrNoBrowser, strings.Join(candidates, ", "))
}

// Rasterize implements Rasterizer. The message cannot run scripts or read local
// files and, unless opts allows it, cannot reach the network.
func (b *Browser) Rasterize(ctx context.Context, mailHTML []byte, inline map[string][]byte, opts RasterOptions) ([]byte, error) {
	width, scale := opts.WidthPx, opts.Scale
	if width <= 0 {
		width = defaultRasterWidth
	}
	if scale <= 0 {
		scale = 1
	}
	height := min(maxPageHeight, int(maxImageHeight/scale))

	dir, err := os.MkdirTemp("", "rex-mail-raster-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	page, shot := filepath.Join(dir, "mail.html"), filepath.Join(dir, "shot.png")
	document := framed(string(mailHTML), inline, width, height, opts.AllowRemote)
	if err := os.WriteFile(page, []byte(document), 0o600); err != nil {
		return nil, err
	}

	args := []string{
		"--headless", "--disable-gpu", "--hide-scrollbars", "--mute-audio",
		"--no-first-run", "--no-default-browser-check", "--disable-extensions",
		"--disable-background-networking", "--disable-component-update", "--disable-sync",
		"--use-mock-keychain", "--password-store=basic",
		"--user-data-dir=" + filepath.Join(dir, "profile"),
		fmt.Sprintf("--window-size=%d,%d", width, height),
		fmt.Sprintf("--force-device-scale-factor=%g", scale),
		"--virtual-time-budget=5000", "--run-all-compositor-stages-before-draw",
		"--screenshot=" + shot,
	}
	proxy := opts.Proxy
	if !opts.AllowRemote {
		proxy = "127.0.0.1:1" // one that is not there
	}
	if proxy != "" {
		// Every request goes to the proxy, loopback ones too, and the browser
		// resolves no name itself.
		args = append(args,
			"--proxy-server="+proxy,
			"--proxy-bypass-list=<-loopback>",
			"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1")
	}
	args = append(args, (&url.URL{Scheme: "file", Path: page}).String())

	ctx, cancel := context.WithTimeout(ctx, rasterTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.path, args...)
	cmd.WaitDelay = time.Second
	output, runErr := cmd.CombinedOutput()
	picture, err := os.ReadFile(shot)
	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("rasterising: %w", ctx.Err())
	case err != nil:
		last := strings.TrimSpace(string(output[max(len(output)-500, 0):]))
		return nil, fmt.Errorf("the browser drew nothing: %w: %s", errors.Join(runErr, err), last)
	}
	return trimBottom(picture, int(math.Round(bottomMargin*scale)))
}

var cidReference = regexp.MustCompile(`(?i)\bcid:([^"'\s()<>]+)`)

// framed is the page that the browser is given. The message goes in a frame of
// the wanted width, because a window cannot be narrower than 500px. The frame's
// sandbox stops scripts, forms and redirects, and the policy, which the frame
// inherits, stops every load that is not allowed here.
func framed(mailHTML string, inline map[string][]byte, width, height int, allowRemote bool) string {
	mailHTML = cidReference.ReplaceAllStringFunc(mailHTML, func(ref string) string {
		id := ref[len("cid:"):]
		data, ok := inline[id]
		if unescaped, err := url.PathUnescape(id); !ok && err == nil {
			data, ok = inline[unescaped]
		}
		if !ok {
			return ref
		}
		return "data:" + contentType(data) + ";base64," + base64.StdEncoding.EncodeToString(data)
	})

	remote := ""
	if allowRemote {
		remote = " http: https:"
	}
	policy := fmt.Sprintf("default-src 'none'; img-src data:%[1]s; style-src 'unsafe-inline'%[1]s; font-src data:%[1]s", remote)
	// Without allow-same-origin the frame is drawn by another process, which the
	// screenshot misses.
	return fmt.Sprintf(`<!DOCTYPE html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="%s">`+
		`<body style="margin:0"><iframe sandbox="allow-same-origin" style="display:block;border:0;width:%dpx;height:%dpx" srcdoc="%s"></iframe>`,
		policy, width, height, html.EscapeString(mailHTML))
}

func contentType(data []byte) string {
	t := http.DetectContentType(data)
	if !strings.HasPrefix(t, "image/") && bytes.Contains(data, []byte("<svg")) {
		return "image/svg+xml"
	}
	return t
}

// trimBottom cuts off the rows at the bottom of a screenshot that hold only
// background, all but margin of them.
func trimBottom(data []byte, margin int) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("reading the screenshot: %w", err)
	}
	var pix []byte
	var stride int
	switch m := img.(type) {
	case *image.RGBA:
		pix, stride = m.Pix, m.Stride
	case *image.NRGBA:
		pix, stride = m.Pix, m.Stride
	default:
		return data, nil
	}
	width, height := img.Bounds().Dx(), img.Bounds().Dy()
	row := func(y int) []byte { return pix[y*stride:][:width*4] }
	background := bytes.Repeat(row(height - 1)[:4], width)
	end := height
	for end > 0 && bytes.Equal(row(end-1), background) {
		end--
	}
	end = min(end+margin, height)

	var out bytes.Buffer
	cropped := img.(interface {
		SubImage(image.Rectangle) image.Image
	}).SubImage(image.Rect(0, 0, width, end))
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, cropped); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

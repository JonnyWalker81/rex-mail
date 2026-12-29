package render

import (
	"bytes"
	"context"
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
	"strings"
	"time"
)

// RasterOptions says how large to draw a page and what it may load.
type RasterOptions struct {
	WidthPx     int     // the width the page is laid out to, in CSS pixels; 0 means 680
	Scale       float64 // image pixels for each CSS pixel; 0 means 1
	AllowRemote bool    // fetch remote images and styles, which tells the sender
	// Proxy is the host:port of an HTTP proxy on the loopback interface that
	// every remote request goes through. AllowRemote needs one.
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
	// How long the page has by the browser's own clock, in milliseconds.
	virtualTime = 5000
)

// Browser rasterises with a Chromium-family browser, run headless once for each
// page with a profile of its own.
type Browser struct{ path string }

// FindBrowser returns the browser that REXMAIL_BROWSER names, or else one in
// the usual places.
func FindBrowser() (*Browser, error) {
	path := os.Getenv("REXMAIL_BROWSER")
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

// Picture is a page as it is drawn.
type Picture struct {
	PNG   []byte
	Links []PictureLink // in the order of the page
}

// PictureLink is a link of a picture and the parts of the image that show it.
type PictureLink struct {
	URL   string
	Areas []image.Rectangle // in image pixels, from the top, never empty
	// Misleading says that the words of the link name another address.
	Misleading bool
}

// Rasterize returns a picture of the whole page. inline holds the parts that the
// HTML refers to as cid:, by Content-ID. The message cannot run scripts or read
// local files and, unless opts allows it, cannot reach the network. A message
// too large to draw is refused with ErrPageTooLarge.
func (b *Browser) Rasterize(ctx context.Context, mailHTML []byte, inline map[string][]byte, opts RasterOptions) (Picture, error) {
	width, scale := opts.WidthPx, opts.Scale
	if width <= 0 {
		width = defaultRasterWidth
	}
	if scale <= 0 {
		scale = 1
	}
	height := min(maxPageHeight, int(maxImageHeight/scale))
	proxy := "127.0.0.1:1" // one that is not there
	if opts.AllowRemote {
		if opts.Proxy == "" {
			return Picture{}, errors.New("remote content is allowed only through a proxy")
		}
		proxy = opts.Proxy
	}
	filled, err := fill(string(mailHTML), inline, opts.AllowRemote)
	if err != nil {
		return Picture{}, err
	}

	dir, err := os.MkdirTemp("", "rex-mail-raster-")
	if err != nil {
		return Picture{}, err
	}
	defer os.RemoveAll(dir)
	page, shot := filepath.Join(dir, "mail.html"), filepath.Join(dir, "shot.png")
	document := framed(filled, width, height, opts.AllowRemote)
	if err := os.WriteFile(page, []byte(document), 0o600); err != nil {
		return Picture{}, err
	}

	args := []string{
		"--headless", "--disable-gpu", "--hide-scrollbars", "--mute-audio",
		"--no-first-run", "--no-default-browser-check", "--disable-extensions",
		"--disable-background-networking", "--disable-component-update", "--disable-sync",
		"--use-mock-keychain", "--password-store=basic",
		"--user-data-dir=" + filepath.Join(dir, "profile"),
		fmt.Sprintf("--window-size=%d,%d", width, height),
		fmt.Sprintf("--force-device-scale-factor=%g", scale),
		fmt.Sprintf("--virtual-time-budget=%d", virtualTime), "--run-all-compositor-stages-before-draw",
		"--screenshot=" + shot,
		// The page as the script left it, which has where the links are.
		"--dump-dom",
		// Every request goes to the proxy, loopback ones too, and the browser
		// resolves no name itself.
		"--proxy-server=" + proxy,
		"--proxy-bypass-list=<-loopback>",
		"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
	}
	args = append(args, (&url.URL{Scheme: "file", Path: page}).String())

	ctx, cancel := context.WithTimeout(ctx, rasterTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.path, args...)
	cmd.WaitDelay = time.Second
	var dom, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &dom, &stderr
	runErr := cmd.Run()
	picture, err := os.ReadFile(shot)
	switch {
	case ctx.Err() != nil:
		return Picture{}, fmt.Errorf("rasterising: %w", ctx.Err())
	case err != nil:
		output := stderr.Bytes()
		last := strings.TrimSpace(string(output[max(len(output)-500, 0):]))
		return Picture{}, fmt.Errorf("the browser drew nothing: %w: %s", errors.Join(runErr, err), last)
	}
	picture, err = trimBottom(picture, int(math.Round(bottomMargin*scale)))
	if err != nil {
		return Picture{}, err
	}
	return Picture{PNG: picture, Links: readLinks(dom.Bytes(), scale, picture)}, nil
}

// framed is the page that the browser is given. The message goes in a frame of
// the wanted width, because a window cannot be narrower than 500px. The frame's
// sandbox stops the message's scripts, forms and redirects, and the policy, which
// the frame inherits, stops every load that is not allowed here. The one script
// that runs is linkScript, outside the frame. The frame is in a shadow root so
// that the dump of the page does not repeat the message.
func framed(mailHTML string, width, height int, allowRemote bool) string {
	remote := " http: https:"
	if !allowRemote {
		remote, mailHTML = "", greyBoxes+mailHTML
	}
	policy := fmt.Sprintf("default-src 'none'; img-src data:%[1]s; style-src 'unsafe-inline'%[1]s; font-src data:%[1]s; script-src 'sha256-%[2]s'",
		remote, linkScriptHash)
	// Without allow-same-origin the frame is drawn by another process, which the
	// screenshot misses.
	// The frame takes the base from here, without which "//host/image" would be
	// a file.
	return fmt.Sprintf(`<!DOCTYPE html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="%s"><base href="https://mail.invalid/">`+
		`<body style="margin:0"><div><template shadowrootmode="open">`+
		`<iframe sandbox="allow-same-origin" style="display:block;border:0;width:%dpx;height:%dpx" srcdoc="%s"></iframe>`+
		`</template></div><pre hidden></pre><script>%s</script>`,
		policy, width, height, html.EscapeString(mailHTML), linkScript)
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

package remote_test

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"rex-mail/internal/remote"
	"rex-mail/internal/render"
)

// draw rasterises a page that loads from address through the loader's proxy,
// and reports whether the picture from there is in it.
func draw(t *testing.T, l remote.Loader, address string) bool {
	t.Helper()
	browser, err := render.FindBrowser()
	if errors.Is(err, render.ErrNoBrowser) {
		t.Skipf("raster tests need a browser, set REXMAIL_BROWSER: %v", err)
	}
	proxy, stop, err := l.Proxy()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	page := strings.ReplaceAll(`<link rel="stylesheet" href="URL/style"><body style="margin:0">
		<img src="URL/img"><img src="LOCAL/localhost">`, "URL", address)
	page = strings.Replace(page, "LOCAL", strings.Replace(address, "127.0.0.1", "localhost", 1), 1)
	shot, err := browser.Rasterize(context.Background(), []byte(page), nil,
		render.RasterOptions{WidthPx: 500, AllowRemote: true, Proxy: proxy})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(shot.PNG))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := img.At(20, 20).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255} == color.RGBA{255, 0, 255, 255}
}

func TestTheBrowserReachesTheWebOnlyThroughTheGuard(t *testing.T) {
	address, connections := remote.Listener(t)
	if drawn := draw(t, remote.Loader{}, address); drawn || connections.Load() > 0 {
		t.Errorf("loopback was reached: %d connections, drawn %v", connections.Load(), drawn)
	}
	if drawn := draw(t, remote.Anywhere, address); !drawn || connections.Load() == 0 {
		t.Errorf("with every address allowed: %d connections, drawn %v", connections.Load(), drawn)
	}
}

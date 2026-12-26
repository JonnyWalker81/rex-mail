package remote

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"rex-mail/internal/render"
)

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.215.14": true, "2606:4700::1111": true,
		"127.0.0.1": false, "127.9.9.9": false, "::1": false, "0.0.0.0": false, "::": false,
		"10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false, "fd00::1": false,
		"169.254.169.254": false, "fe80::1": false, "224.0.0.1": false, "ff02::1": false,
		"100.89.134.109": false, "255.255.255.255": false, "198.18.0.1": false,
		"::ffff:127.0.0.1": false, "::ffff:192.168.1.1": false, "64:ff9b::7f00:1": false,
		"2002:7f00:1::": false, "::7f00:1": false, "fec0::1": false,
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v, want %v", addr, got, want)
		}
	}
}

var picture = func() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:], []byte{255, 0, 255, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}()

// listener is a web server on loopback that counts the connections to it.
func listener(t *testing.T) (address string, connections *atomic.Int32) {
	t.Helper()
	connections = new(atomic.Int32)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Write(make([]byte, maxImageBytes+1))
		case "/away":
			http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
		case "/missing":
			http.NotFound(w, r)
		default:
			w.Header().Set("Content-Type", "image/png")
			w.Write(picture)
		}
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)
	return server.URL, connections
}

var anywhere = Loader{Allowed: func(netip.Addr) bool { return true }}

func TestFetchDoesNotReachTheMachineItself(t *testing.T) {
	address, connections := listener(t)
	urls := []string{address + "/a", strings.Replace(address, "127.0.0.1", "localhost", 1) + "/b",
		strings.Replace(address, "127.0.0.1", "[::ffff:127.0.0.1]", 1) + "/c"}
	if got := (Loader{}).Fetch(context.Background(), urls); len(got) > 0 || connections.Load() > 0 {
		t.Errorf("got %d of them over %d connections", len(got), connections.Load())
	}
	if got := anywhere.Fetch(context.Background(), urls); !bytes.Equal(got[urls[0]], picture) || connections.Load() == 0 {
		t.Errorf("with every address allowed, got %d over %d connections", len(got), connections.Load())
	}
}

func TestFetchChecksWhereARedirectGoes(t *testing.T) {
	target, connections := listener(t)
	first, _ := listener(t)
	start := []string{first + "/away?to=" + url.QueryEscape(target+"/a")}
	// Only the first connection is allowed, as if the redirect led to a private
	// address.
	var dials atomic.Int32
	once := Loader{Allowed: func(netip.Addr) bool { return dials.Add(1) == 1 }}
	if got := once.Fetch(context.Background(), start); len(got) > 0 || connections.Load() > 0 {
		t.Errorf("the redirect was followed: %d connections", connections.Load())
	}
	if got := anywhere.Fetch(context.Background(), start); len(got) != 1 || connections.Load() == 0 {
		t.Errorf("with every address allowed, got %d over %d connections", len(got), connections.Load())
	}
}

func TestTheProxyTunnelsOnlyToAllowedAddresses(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	get := func(l Loader) error {
		proxy, stop, err := l.Proxy()
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		transport := server.Client().Transport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: proxy})
		resp, err := (&http.Client{Transport: transport}).Get(server.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	if err := get(Loader{}); err == nil || requests.Load() > 0 {
		t.Errorf("a tunnel to loopback was made: %v", err)
	}
	if err := get(anywhere); err != nil || requests.Load() != 1 {
		t.Errorf("with every address allowed: %v", err)
	}
}

func TestFetchLeavesOutWhatItShouldNotKeep(t *testing.T) {
	address, _ := listener(t)
	got := anywhere.Fetch(context.Background(), []string{
		address + "/a", address + "/big", address + "/missing", "file:///etc/passwd", "ftp://example.org/a",
	})
	if len(got) != 1 || got[address+"/a"] == nil {
		t.Errorf("got %d of them", len(got))
	}
}

// draw rasterises a page that loads from address through the loader's proxy,
// and reports whether the picture from there is in it.
func draw(t *testing.T, l Loader, address string) bool {
	t.Helper()
	browser, err := render.FindBrowser("")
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
	img, err := png.Decode(bytes.NewReader(shot))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := img.At(20, 20).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255} == color.RGBA{255, 0, 255, 255}
}

func TestTheBrowserReachesTheWebOnlyThroughTheGuard(t *testing.T) {
	address, connections := listener(t)
	if drawn := draw(t, Loader{}, address); drawn || connections.Load() > 0 {
		t.Errorf("loopback was reached: %d connections, drawn %v", connections.Load(), drawn)
	}
	if drawn := draw(t, anywhere, address); !drawn || connections.Load() == 0 {
		t.Errorf("with every address allowed: %d connections, drawn %v", connections.Load(), drawn)
	}
}

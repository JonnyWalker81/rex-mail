package render

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// pageKeeper stands in for the browser: it keeps the page that it is given and
// draws a blank picture. It returns where the page is kept.
func pageKeeper(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	dir := t.TempDir()
	page, picture, script := filepath.Join(dir, "page.html"), filepath.Join(dir, "blank.png"), filepath.Join(dir, "browser")
	if err := os.WriteFile(picture, solid(t, blue), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(`#!/bin/sh
for a; do case $a in
--screenshot=*) shot=${a#--screenshot=} ;;
file://*) page=${a#file://} ;;
esac; done
cp "$page" '`+page+`' && cp '`+picture+`' "$shot"
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REXMAIL_BROWSER", script)
	return page
}

func pageOf(t *testing.T, mailHTML string, inline map[string][]byte, opts RasterOptions) (string, error) {
	t.Helper()
	kept := pageKeeper(t)
	_, err := browser(t).Rasterize(context.Background(), []byte(mailHTML), inline, opts)
	page, _ := os.ReadFile(kept)
	return string(page), err
}

func TestInlinePartsAreWrittenOnlyWhereTheyAreLoadedFrom(t *testing.T) {
	part := solid(t, red)
	encoded := base64.StdEncoding.EncodeToString(part)
	page, err := pageOf(t, `<style>p { background: url("cid:a") } q { cursor: url(cid:a) }</style>
		<img src="cid:a"><img SRC=' CID:a '><table background="cid:a"></table><video poster="cid:a"></video>
		<div style="background-image: url('cid:a')"></div>
		<p title="cid:a">See cid:a and url(cid:a)</p><!-- cid:a --><a href="cid:a" alt="cid:a">cid:a</a>`,
		map[string][]byte{"a": part}, RasterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(page, encoded); n != 7 {
		t.Errorf("the part is written %d times, want 7", n)
	}
	if !strings.Contains(page, "See cid:a and url(cid:a)") {
		t.Error("the text of the message was rewritten")
	}
}

func TestAMessageTooLargeToDrawIsRefused(t *testing.T) {
	inline := map[string][]byte{"a": make([]byte, 1<<20)}
	for name, mailHTML := range map[string]string{
		"many references":    strings.Repeat(`<img src="cid:a">`, 100),
		"one attribute":      `<div style="` + strings.Repeat("background:url(cid:a);", 100) + `">`,
		"a stylesheet":       "<style>" + strings.Repeat("p{background:url(cid:a)}", 100) + "</style>",
		"nothing to put in":  strings.Repeat("x", 65<<20),
		"grows when escaped": strings.Repeat(`"`, 14<<20),
	} {
		page, err := pageOf(t, mailHTML, inline, RasterOptions{})
		if !errors.Is(err, ErrPageTooLarge) || page != "" {
			t.Errorf("%s: a page of %d bytes was drawn, error %v", name, len(page), err)
		}
	}
	// Writing about a part costs nothing.
	if _, err := pageOf(t, strings.Repeat("cid:a ", 1000), inline, RasterOptions{}); err != nil {
		t.Error(err)
	}
}

func TestRemoteContentNeedsAProxy(t *testing.T) {
	if page, err := pageOf(t, "x", nil, RasterOptions{AllowRemote: true}); err == nil || page != "" {
		t.Errorf("drawn with the network open, error %v", err)
	}
}

func TestWhatLoadsFromTheWeb(t *testing.T) {
	for page, want := range map[string]bool{
		`<img src="https://example.com/a.png">`:                                           true,
		`<IMG SRC=" //example.com/a.png">`:                                                true,
		`<img srcset="a.png 1x, https://example.com/a.png 2x">`:                           true,
		`<table background="http://example.com/a.png">`:                                   true,
		`<td style="background:URL( 'https://example.com/a.png' )">`:                      true,
		`<style>@import "https://example.com/a.css";</style>`:                             true,
		`<style>p{}</style><style>p{background:url(//example.com/a)}</style>`:             true,
		`<link rel="stylesheet" href="https://example.com/a.css">`:                        true,
		`<a href="https://example.com/">https://example.com/</a>`:                         false,
		`<img src="cid:a"><img src="data:image/png;base64,//8=">`:                         false,
		`<p>url(https://example.com/a.png)</p>`:                                           false,
		`<base href="https://example.com/"><img src="a.png">`:                             true,
		`<img src="https:/example.com/a.png">`:                                            true,
		"<img src=\"ht\ntps://example.com/a.png\">":                                       true,
		`<svg><image href="https://example.com/a.png"/></svg>`:                            true,
		`<svg><image xlink:href="//example.com/a.png"/></svg>`:                            true,
		`<p style='background:image-set("https://example.com/a" 1x)'>`:                    true,
		`<p style="background:url(\68ttp://example.com/a)">`:                              true,
		`<p style="background:url('http:\\example.com/a')">`:                              true,
		`<p style="background:u\72l(//example.com/a)">`:                                   true,
		`<style>@import/**/"//example.com/a.css";</style>`:                                true,
		`<p style="background:url( 'cid:a' );width:100%\9">`:                              false,
		`<style>p{background:url(data:image/png;base64,//8=)}</style>`:                    false,
		`<img srcset="cid:a 1x, data:image/png;base64,//8= 2x">`:                          false,
		`<img src=""><title>a</title><table background="#">`:                              false,
		`<style><!-- p{color:red} --></style>`:                                            false,
		`<noscript><img src="https://example.com/a.png"></noscript>`:                      true,
		`<img src="` + strings.Repeat(" ", 90) + `https://example.com/a.png">`:            true,
		`<svg><style/></svg><p style="background:url(//example.com/a)">`:                  true,
		`<style>i{content:"/*"}p{background:url(//example.com/a)}b{content:"*/"}</style>`: true,
	} {
		if got := loadsFromWeb(t.Context(), page); got != want {
			t.Errorf("%s: %v, want %v", page, got, want)
		}
	}
}

func TestABlockedImageLeavesNoAddressBehind(t *testing.T) {
	const page = `<picture><source srcset="https://example.com/s 2x"><img srcset="//example.com/t" src="https://example.com/u" alt="&lt;b&gt; &amp;"></picture><img src="cid:a">`
	got, err := fill(page, map[string][]byte{"a": []byte("GIF89a")}, false)
	if err != nil || strings.Contains(got, "example.com") || strings.Count(got, " src=") != 1 {
		t.Errorf("%v: %s", err, got)
	}
	if got, _ := fill(page, nil, true); got != page {
		t.Errorf("changed when it may load: %s", got)
	}
}

func TestABlockedImageKeepsAPictureThatTheMessageCarries(t *testing.T) {
	got, err := fill(`<img src="cid:a" srcset="https://example.com/a 2x">`, map[string][]byte{"a": []byte("GIF89a")}, false)
	if err != nil || strings.Contains(got, "example.com") || !strings.Contains(got, "data:image/gif") {
		t.Errorf("%v: %s", err, got)
	}
}

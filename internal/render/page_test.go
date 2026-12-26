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

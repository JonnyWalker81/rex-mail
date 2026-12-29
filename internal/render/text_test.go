package render

import (
	"bytes"
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"rex-mail/internal/remote"
	"rex-mail/internal/term"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var widths = []int{40, 80}

func fixtures(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", "*.eml"))
	if err != nil || len(paths) < 10 {
		t.Fatalf("found %d fixtures: %v", len(paths), err)
	}
	var names []string
	for _, p := range paths {
		names = append(names, strings.TrimSuffix(filepath.Base(p), ".eml"))
	}
	return names
}

func lineText(l Line) string {
	var b strings.Builder
	for _, s := range l.Spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

// dump writes a Doc the way the golden files hold it: the text, then where the
// links go.
func dump(doc Doc) string {
	var text, links strings.Builder
	for i, line := range doc.Lines {
		text.WriteString(lineText(line) + "\n")
		for _, s := range line.Spans {
			if s.Link != "" {
				fmt.Fprintf(&links, "%d %q -> %s\n", i+1, s.Text, s.Link)
			}
		}
	}
	if links.Len() > 0 {
		text.WriteString("--- links\n" + links.String())
	}
	if len(doc.Images) > 0 {
		text.WriteString("--- images\n")
	}
	for _, i := range doc.Images {
		kind := "placeholder"
		if i.Data != nil {
			kind = "picture"
		}
		fmt.Fprintf(&text, "%d,%d %s cid=%q url=%q alt=%q link=%q %dx%dpx %dx%d cells\n",
			i.Line+1, i.Column, kind, i.CID, i.URL, i.Alt, i.Link, i.Width, i.Height, i.Columns, i.Rows)
	}
	return text.String()
}

func TestGolden(t *testing.T) {
	for _, name := range fixtures(t) {
		m := parse(t, fixture(t, name))
		for _, width := range widths {
			path := filepath.Join("testdata", "golden", fmt.Sprintf("%s.%d.txt", name, width))
			got := dump(Text(t.Context(), m, TextOptions{Width: width}))
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s differs; run go test ./internal/render -update and read the diff.\ngot:\n%s", path, got)
			}
		}
	}
}

// Whatever a message holds, a Doc can be sent to a terminal.
func checkSafe(t testing.TB, doc Doc, width int) {
	t.Helper()
	for i, line := range doc.Lines {
		if n := term.Width(lineText(line)); n > width {
			t.Errorf("line %d is %d cells wide, more than %d: %q", i+1, n, width, lineText(line))
		}
		for _, s := range line.Spans {
			if strings.ContainsFunc(s.Text+s.Link, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) {
				t.Errorf("line %d: unsafe span %q -> %q", i+1, s.Text, s.Link)
			}
			if s.Link != "" && !remote.Openable(s.Link) {
				t.Errorf("line %d: link %q", i+1, s.Link)
			}
		}
	}
}

func TestTextIsSafe(t *testing.T) {
	for _, name := range fixtures(t) {
		m := parse(t, fixture(t, name))
		for width := 8; width <= 100; width++ {
			checkSafe(t, Text(t.Context(), m, TextOptions{Width: width}), width)
		}
	}
}

func FuzzText(f *testing.F) {
	paths, _ := filepath.Glob(filepath.Join("testdata", "*.eml"))
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(raw, 40)
	}
	f.Fuzz(func(t *testing.T, raw []byte, width int) {
		m, err := Parse(raw)
		if err != nil {
			return
		}
		width = min(max(width, 8), 200)
		doc := Text(t.Context(), m, TextOptions{Width: width})
		checkSafe(t, doc, width)
		// One block may run over the limit, and the notices follow it.
		if len(doc.Lines) > maxLines+3 {
			t.Errorf("%d lines", len(doc.Lines))
		}
	})
}

// spanWith finds the span that holds text.
func spanWith(t *testing.T, doc Doc, text string) Span {
	t.Helper()
	for _, line := range doc.Lines {
		for _, s := range line.Spans {
			if strings.Contains(s.Text, text) {
				return s
			}
		}
	}
	t.Fatalf("no span holds %q in:\n%s", text, dump(doc))
	return Span{}
}

func TestTextTellsWhichAddressesHaveMisleadingWords(t *testing.T) {
	doc := html40(`<p><a href="https://evil.example.net/a">https://bank.example.org</a></p>
		<ul><li><a href="https://evil.example.net/list">bank.example.org</a></li></ul>
		<table border="1"><tr><th>h</th><th>i</th></tr><tr><td><a href="https://evil.example.net/table">bank.example.org</a></td><td>x</td></tr></table>
		<blockquote><a href="https://evil.example.net/quote">bank.<span style="opacity:0">x</span>example.org</a></blockquote>
		<p><a href="https://example.com/">example.com</a> <a href="https://example.org/words">words</a></p>`)
	want := map[string]bool{"https://evil.example.net/a": true, "https://evil.example.net/list": true,
		"https://evil.example.net/table": true, "https://evil.example.net/quote": true}
	if !maps.Equal(doc.Misleading, want) {
		t.Errorf("misleading are %v, want %v", doc.Misleading, want)
	}
}

func html40(body string) Doc {
	return Text(context.Background(), Mail{HTML: body}, TextOptions{Width: 40})
}

func TestColoursStayReadable(t *testing.T) {
	const body = `<p><span style="color:#222222">ink</span> <font color="#ffffff">snow</font> <span style="color: rgb(217, 48, 37)">red</span></p>`
	for text, want := range map[string]term.Color{
		"ink":  {}, // too dark to read on the page, so it takes the terminal's colour
		"snow": term.RGB(255, 255, 255),
		"red":  term.RGB(217, 48, 37),
	} {
		if got := spanWith(t, html40(body), text).Style.FG; got != want {
			t.Errorf("%q: FG = %v, want %v", text, got, want)
		}
	}
}

func TestBackgrounds(t *testing.T) {
	doc := html40(`<table bgcolor="#336699"><tr><td><p>A long paragraph on a coloured panel, not a button at all.</p></td></tr></table>
		<table><tr><td bgcolor="#1a73e8"><a href="https://example.com/" style="color:#1a73e8">Confirm</a></td></tr></table>
		<p><span style="background-color:yellow">marked</span></p>`)
	if bg := spanWith(t, doc, "long paragraph").Style.BG; bg != (term.Color{}) {
		t.Errorf("a panel painted its text: %v", bg)
	}
	if s := spanWith(t, doc, "Confirm").Style; s.BG != term.RGB(0x1a, 0x73, 0xe8) || s.FG != term.RGB(255, 255, 255) {
		t.Errorf("button style = %+v", s)
	}
	if s := spanWith(t, doc, "marked").Style; s.BG != term.RGB(255, 255, 0) || s.FG != term.RGB(0, 0, 0) {
		t.Errorf("highlight style = %+v", s)
	}
}

func TestEmphasis(t *testing.T) {
	doc := html40(`<h2>Head</h2><p><b>bold</b> <em>lean</em> <u>under</u> <span style="font-weight:700">heavy</span></p>`)
	for text, want := range map[string]term.Style{
		"Head": {Bold: true}, "bold": {Bold: true}, "lean": {Italic: true}, "under": {Underline: true}, "heavy": {Bold: true},
	} {
		if got := spanWith(t, doc, text).Style; got != want {
			t.Errorf("%q: %+v", text, got)
		}
	}
}

func TestPlainBodyWhenHTMLShowsNothing(t *testing.T) {
	doc := Text(t.Context(), Mail{HTML: `<div style="display:none">hidden</div><img src="x" alt="">`, Plain: "the plain one"}, TextOptions{Width: 40})
	if got := dump(doc); got != "the plain one\n" {
		t.Errorf("got %q", got)
	}
}

func TestMisleadingLinksShowWhereTheyGo(t *testing.T) {
	for _, c := range []struct {
		words, href, shown string // shown is empty for an honest link
	}{
		{"https://www.example.com/login", "https://evil.example.net/login", "https://evil.example.net/login"},
		{"example.com", "https://example.com.evil.example.net/", "https://example.com.evil.example.net/"},
		{"example.com", "https://example.com@evil.example.net/x", "https://evil.example.net/…"},
		{"<b>www.</b>example.com", "https://evil.example.net/", "https://evil.example.net/"},
		{"help@example.com", "mailto:help@example.net", "mailto:help@example.net"},
		{"example.com", "https://www.example.com/a", ""},
		{"example.com", "https://click.example.com/a", ""},
		{"help@example.com", "mailto:help@example.com?subject=hi", ""},
		{"report.pdf", "https://files.example.com/1", ""},
		{"Read more at example.com today", "https://evil.example.net/", ""},
	} {
		doc := Text(t.Context(), Mail{HTML: fmt.Sprintf(`<a href="%s">%s</a>`, c.href, c.words)}, TextOptions{Width: 200})
		_, note, noted := strings.Cut(dump(Doc{Lines: doc.Lines[:1]}), " (→ ")
		note, _, _ = strings.Cut(note, ")\n")
		if noted != (c.shown != "") || note != c.shown {
			t.Errorf("%q -> %q: shows %q, want %q", c.words, c.href, note, c.shown)
		}
	}
}

func TestOnlyWebAndMailLinks(t *testing.T) {
	for href, want := range map[string]string{
		"https://example.com/a b":    "https://example.com/a%20b",
		"https://example.com/?q=é":   "https://example.com/?q=%C3%A9",
		"  http://example.com/\n ":   "http://example.com/",
		"MAILTO:ada@example.com":     "mailto:ada@example.com",
		"javascript:alert(1)":        "",
		"java&#9;script:alert(1)":    "",
		"data:text/html,x":           "",
		"file:///etc/passwd":         "",
		"//example.com/x":            "",
		"/relative":                  "",
		"https://example.com/&#27;x": "",
	} {
		doc := html40(fmt.Sprintf(`<a href="%s">here</a>`, href))
		if got := spanWith(t, doc, "here").Link; got != want {
			t.Errorf("%q: link %q, want %q", href, got, want)
		}
	}
}

func TestHiddenContentIsLeftOut(t *testing.T) {
	doc := html40(`<div style="display: none !important">a</div><div style="visibility:hidden">b</div>
		<div style="max-height:0;overflow:hidden">c</div><span style="font-size:0">d</span><div style="opacity:0">e</div>
		<p hidden>f</p><style>g</style><script>h</script><p>&zwnj;&nbsp;&zwnj;</p><p>shown</p>`)
	if got := dump(doc); got != "shown\n" {
		t.Errorf("got %q", got)
	}
}

// pictureData is a JPEG of the given size as a data: address.
func pictureData(t *testing.T, width, height int) string {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestPictures(t *testing.T) {
	body := `<p>before</p><img src="` + pictureData(t, 800, 400) + `" alt="chart"><p>after</p>`

	doc := Text(t.Context(), Mail{HTML: body}, TextOptions{Width: 40})
	if len(doc.Images) != 1 {
		t.Fatalf("images = %d", len(doc.Images))
	}
	img := doc.Images[0]
	if !bytes.HasPrefix(img.Data, []byte("\x89PNG")) {
		t.Error("a JPEG is not handed on as a PNG")
	}
	// 40 columns of 8px hold the 800x400 picture at 320x160px, ten rows.
	if img.Columns != 40 || img.Rows != 10 || img.Width != 800 || img.Height != 400 {
		t.Errorf("box = %dx%d of %dx%d", img.Columns, img.Rows, img.Width, img.Height)
	}
	if got := lineText(doc.Lines[img.Line+img.Rows+1]); got != "after" {
		t.Errorf("the line after the room for the picture is %q", got)
	}

	tall := Text(t.Context(), Mail{HTML: `<img src="` + pictureData(t, 100, 4000) + `">`}, TextOptions{Width: 80})
	if i := tall.Images[0]; i.Rows != 32 || i.Columns < 1 || i.Columns > 2 {
		t.Errorf("a tall picture's box = %dx%d", i.Columns, i.Rows)
	}
}

func TestPictureInAQuoteIsIndented(t *testing.T) {
	doc := html40(`<blockquote><ul><li><img src="` + pictureData(t, 16, 16) + `"></li></ul></blockquote>`)
	if i := doc.Images[0]; i.Column != 4 || i.Line != 0 {
		t.Errorf("picture at %d,%d", i.Line, i.Column)
	}
}

func TestTableTooWideForColumns(t *testing.T) {
	m := parse(t, fixture(t, "datatable"))
	got := dump(Text(t.Context(), m, TextOptions{Width: 24}))
	for _, want := range []string{"Item: Compute\n", "Amount: $82.40\n", "Item: Total\nAmount: $111.40\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
}

func TestLayoutTablesFlow(t *testing.T) {
	for name, table := range map[string]string{
		"presentation":  `<table role="presentation"><tr><th>one</th><th>two</th></tr><tr><th>three</th><th>four</th></tr></table>`,
		"single row":    `<table><tr><td>one</td><td>two</td></tr></table>`,
		"spacer column": `<table><tr><td>&nbsp;</td><td>one</td></tr><tr><td>&nbsp;</td><td>two</td></tr></table>`,
		"nested":        `<table><tr><td><table><tr><td>one</td></tr></table></td><td>two</td></tr><tr><td>three</td><td>four</td></tr></table>`,
	} {
		for _, line := range html40(table).Lines {
			if len(strings.Fields(lineText(line))) > 1 {
				t.Errorf("%s: laid out in columns: %q", name, lineText(line))
			}
		}
	}
}

func TestCellsOverColumnsKeepTheirText(t *testing.T) {
	doc := html40(`<table border="1"><tr><td colspan="2">first</td><td colspan="2">second</td></tr></table>`)
	if got := dump(doc); got != "first  second\n" {
		t.Errorf("got %q", got)
	}
}

func TestRemoteImagesAreNamedAndDrawnOnlyFromGivenData(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 16, 32))); err != nil {
		t.Fatal(err)
	}
	m := Mail{HTML: `<img src="https://example.org/a.png" alt="A"><img src="http://example.org/b.png" alt="">
		<img src="https://example.org/open.gif" width="1" height="1"><img src="https://example.org/a.png" alt="again">`}

	doc := Text(t.Context(), m, TextOptions{Width: 40})
	want := []string{"https://example.org/a.png", "http://example.org/b.png"}
	if !slices.Equal(doc.Remote, want) {
		t.Errorf("remote images are %q, want %q", doc.Remote, want)
	}
	for _, ref := range doc.Images {
		if ref.Data != nil {
			t.Errorf("%s has data that was not given", ref.URL)
		}
	}

	doc = Text(t.Context(), m, TextOptions{Width: 40, Remote: map[string][]byte{want[1]: picture.Bytes()}})
	if len(doc.Lines) < 2 || !slices.ContainsFunc(doc.Images, func(ref ImageRef) bool { return ref.URL == want[1] && ref.Data != nil }) {
		t.Errorf("the image that was given is not drawn: %+v", doc.Images)
	}
}

// A terminal may open a hyperlink by itself, without the check that rex-mail
// makes before it opens one.
func TestNoHyperlinkToAnAddressThatWouldNotBeOpened(t *testing.T) {
	for _, href := range []string{
		"http://localhost:3000/",
		"http://127.1/",
		"http://[::1]:80/",
		"http://2130706433/",
		"http://localtest.me/",
		"https://example.org/?next=http://localhost:5432/",
	} {
		for _, doc := range []Doc{
			Text(t.Context(), Mail{HTML: `<p><a href="` + href + `">Your console</a></p>`}, TextOptions{Width: 200}),
			Text(t.Context(), Mail{HTML: `<p><a href="` + href + `"><img src="` + pictureData(t, 16, 16) + `"></a></p>`}, TextOptions{Width: 200}),
			Text(t.Context(), Mail{Plain: "Open " + href + " now"}, TextOptions{Width: 200}),
		} {
			var shown strings.Builder
			for _, line := range doc.Lines {
				shown.WriteString(lineText(line) + "\n")
				for _, s := range line.Spans {
					if s.Link != "" || s.Style.Underline {
						t.Errorf("%s: %q is drawn as a link to %q", href, s.Text, s.Link)
					}
				}
			}
			for _, image := range doc.Images {
				if image.Link != "" {
					t.Errorf("%s: a picture links to %q", href, image.Link)
				}
			}
			if !strings.Contains(shown.String(), href) {
				t.Errorf("%s: the destination is not shown:\n%s", href, shown.String())
			}
		}
	}
}

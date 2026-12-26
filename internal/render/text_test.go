package render

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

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
		return text.String() + "--- links\n" + links.String()
	}
	return text.String()
}

func TestGolden(t *testing.T) {
	for _, name := range fixtures(t) {
		m := parse(t, fixture(t, name))
		for _, width := range widths {
			path := filepath.Join("testdata", "golden", fmt.Sprintf("%s.%d.txt", name, width))
			got := dump(Text(m, TextOptions{Width: width}))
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
			scheme, _, _ := strings.Cut(s.Link, ":")
			if s.Link != "" && scheme != "http" && scheme != "https" && scheme != "mailto" {
				t.Errorf("line %d: link %q", i+1, s.Link)
			}
		}
	}
}

func TestTextIsSafe(t *testing.T) {
	for _, name := range fixtures(t) {
		m := parse(t, fixture(t, name))
		for width := 8; width <= 100; width++ {
			checkSafe(t, Text(m, TextOptions{Width: width}), width)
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
		checkSafe(t, Text(m, TextOptions{Width: width}), width)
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

func html40(body string, light bool) Doc {
	return Text(Mail{HTML: body}, TextOptions{Width: 40, Light: light})
}

func TestColoursStayReadable(t *testing.T) {
	const body = `<p><span style="color:#222222">ink</span> <font color="#ffffff">snow</font> <span style="color: rgb(217, 48, 37)">red</span></p>`
	for _, c := range []struct {
		text  string
		light bool
		want  term.Color
	}{
		{"ink", false, term.Color{}},
		{"ink", true, term.RGB(0x22, 0x22, 0x22)},
		{"snow", false, term.RGB(255, 255, 255)},
		{"snow", true, term.Color{}},
		{"red", false, term.RGB(217, 48, 37)},
		{"red", true, term.RGB(217, 48, 37)},
	} {
		if got := spanWith(t, html40(body, c.light), c.text).Style.FG; got != c.want {
			t.Errorf("%q on light=%v: FG = %v, want %v", c.text, c.light, got, c.want)
		}
	}
}

func TestBackgrounds(t *testing.T) {
	doc := html40(`<table bgcolor="#336699"><tr><td><p>A long paragraph on a coloured panel, not a button at all.</p></td></tr></table>
		<table><tr><td bgcolor="#1a73e8"><a href="https://example.com/" style="color:#1a73e8">Confirm</a></td></tr></table>
		<p><span style="background-color:yellow">marked</span></p>`, false)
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
	doc := html40(`<h2>Head</h2><p><b>bold</b> <em>lean</em> <u>under</u> <span style="font-weight:700">heavy</span></p>`, false)
	for text, want := range map[string]term.Style{
		"Head": {Bold: true}, "bold": {Bold: true}, "lean": {Italic: true}, "under": {Underline: true}, "heavy": {Bold: true},
	} {
		if got := spanWith(t, doc, text).Style; got != want {
			t.Errorf("%q: %+v", text, got)
		}
	}
}

func TestPlainBodyWhenHTMLShowsNothing(t *testing.T) {
	doc := Text(Mail{HTML: `<div style="display:none">hidden</div><img src="x">`, Plain: "the plain one"}, TextOptions{Width: 40})
	if got := dump(doc); got != "the plain one\n" {
		t.Errorf("got %q", got)
	}
}

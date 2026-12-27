package render

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"strings"
	"testing"
	"time"
)

// within fails the test if f is not done soon. The inputs given to it take many
// times as long when the work grows with their square.
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: still working after 10s", what)
	}
}

func TestLayoutTimeGrowsWithTheInput(t *testing.T) {
	tabs := "a" + strings.Repeat("\t", 32000) + "b"
	within(t, "tabs", func() { Text(t.Context(), Mail{Plain: tabs}, TextOptions{Width: 80}) })
	within(t, "tabs in the source", func() { Source([]byte(tabs), 80) })
	within(t, "flowed lines", func() {
		Text(t.Context(), Mail{Plain: strings.Repeat("word \n", 170000), flowed: true}, TextOptions{Width: 80})
	})
	within(t, "brackets after an address", func() {
		Text(t.Context(), Mail{Plain: "http://example.com/" + strings.Repeat(")", 1000000)}, TextOptions{Width: 80})
	})
	within(t, "runs of one paragraph", func() {
		Text(t.Context(), Mail{HTML: strings.Repeat("<b>x</b> ", 200000)}, TextOptions{Width: 8})
	})
}

func TestOversizedMessagesAreCutAndSaySo(t *testing.T) {
	for name, m := range map[string]Mail{
		"too many lines":      {Plain: strings.Repeat("line\n", maxLines+10)},
		"too much text":       {Plain: strings.Repeat("word ", maxTextBytes/5+10)},
		"too long a line":     {Plain: strings.Repeat("x", maxLineBytes+10)},
		"too many elements":   {HTML: strings.Repeat("<p>x</p>", maxElements+10)},
		"too much HTML":       {HTML: "<p>x</p><!--" + strings.Repeat("-", maxHTMLBytes) + "-->"},
		"nested too deeply":   {HTML: strings.Repeat("<div>", 600) + "x"},
		"nested, with plain":  {HTML: strings.Repeat("<div>", 600) + "x", Plain: "the plain one"},
		"quoted all the way":  {HTML: strings.Repeat("<blockquote>", 100) + strings.Repeat("x<br>", maxLines+10)},
		"a long table of one": {HTML: "<table border=1>" + strings.Repeat("<tr><td>a</td><td>b</td></tr>", maxLines+10) + "</table>"},
	} {
		var shown strings.Builder
		doc := Text(t.Context(), m, TextOptions{Width: 80})
		for _, line := range doc.Lines {
			shown.WriteString(lineText(line) + "\n")
		}
		if len(doc.Lines) > maxLines+3 {
			t.Errorf("%s: %d lines", name, len(doc.Lines))
		}
		text := strings.ReplaceAll(shown.String(), "\n", "")
		if !strings.Contains(text, "too long") && !strings.Contains(text, "nested too deeply") {
			t.Errorf("%s: nothing says that the message is cut", name)
		}
		if name == "nested, with plain" && !strings.Contains(text, "the plain one") {
			t.Errorf("%s: the plain body is not shown", name)
		}
	}
}

func TestOrdinaryMessagesHaveNoNotice(t *testing.T) {
	doc := Text(t.Context(), Mail{HTML: strings.Repeat("<p>An ordinary paragraph.</p>", 500)}, TextOptions{Width: 80})
	if last := lineText(doc.Lines[len(doc.Lines)-1]); last != "An ordinary paragraph." {
		t.Errorf("ends with %q", last)
	}
}

func TestLayoutStopsWithItsContext(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	for name, m := range map[string]Mail{
		"HTML":  {HTML: strings.Repeat("<p>x</p>", 1000)},
		"plain": {Plain: strings.Repeat("x\n", 1000)},
	} {
		if doc := Text(ctx, m, TextOptions{Width: 80}); len(doc.Lines) > 0 {
			t.Errorf("%s: %d lines were laid out", name, len(doc.Lines))
		}
	}
}

// pngHeader is the start of a PNG of the size given, which is all that is read
// of a PNG before it is shown.
func pngHeader(width, height uint32) []byte {
	header := []byte("IHDR")
	header = binary.BigEndian.AppendUint32(header, width)
	header = binary.BigEndian.AppendUint32(header, height)
	header = append(header, 8, 0, 0, 0, 0)
	out := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d"), header...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(header))
}

func shown(doc Doc) (pictures, placeholders int, text string) {
	for _, img := range doc.Images {
		if img.Data != nil {
			pictures++
		} else {
			placeholders++
		}
	}
	for _, line := range doc.Lines {
		text += lineText(line) + " "
	}
	return pictures, placeholders, text
}

func TestAMessageShowsOnlySoManyPictures(t *testing.T) {
	m := Mail{
		HTML:   strings.Repeat(`<img src="cid:a" alt="logo">`, 1000),
		Inline: map[string][]byte{"a": pngHeader(16, 16)},
	}
	pictures, placeholders, text := shown(Text(t.Context(), m, TextOptions{Width: 80}))
	if pictures != 100 || placeholders != 900 {
		t.Errorf("%d pictures and %d placeholders", pictures, placeholders)
	}
	if !strings.Contains(text, "[image: logo]") || !strings.Contains(text, "not all pictures") {
		t.Errorf("the rest are not said to be left out: %.200q", text)
	}
}

func TestAMessageDecodesOnlySoManyPixels(t *testing.T) {
	m := Mail{Inline: map[string][]byte{}}
	for i := range 12 {
		name := fmt.Sprint(i)
		m.Inline[name] = pngHeader(4096, 4096)
		m.HTML += `<img src="cid:` + name + `">`
	}
	pictures, placeholders, text := shown(Text(t.Context(), m, TextOptions{Width: 80}))
	if pictures != 8 || placeholders != 4 || !strings.Contains(text, "not all pictures") {
		t.Errorf("%d pictures, %d placeholders: %q", pictures, placeholders, text)
	}
}

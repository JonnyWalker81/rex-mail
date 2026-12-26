package render

import (
	"slices"
	"strings"
	"testing"

	"rex-mail/internal/term"
)

func sourceText(lines []Line) []string {
	var out []string
	for _, line := range lines {
		var b strings.Builder
		for _, s := range line.Spans {
			b.WriteString(s.Text)
		}
		out = append(out, b.String())
	}
	return out
}

func TestSourceIsTheMessageAsItArrived(t *testing.T) {
	raw := "Subject: =?utf-8?q?Hi?=\r\nX-Long: 0123456789abcdef\r\n\r\n<p>caf=C3=A9\t\x1b[2J</p>\r\nnot: a header\r\n"
	lines := Source([]byte(raw), 16)
	want := []string{"Subject: =?utf-8", "?q?Hi?=", "X-Long: 01234567", "89abcdef", "", "<p>caf=C3=A9    ", "·[2J</p>", "not: a header"}
	if got := sourceText(lines); !slices.Equal(got, want) {
		t.Errorf("source is %q, want %q", got, want)
	}
	if first := lines[0].Spans[0]; first.Text != "Subject:" || first.Style != (term.Style{Bold: true}) {
		t.Errorf("the header name is %+v", first)
	}
	if body := lines[len(lines)-1].Spans[0]; body.Style != (term.Style{}) {
		t.Errorf("a body line is styled: %+v", body)
	}
}

func TestSourceOfAHugeMessageIsCut(t *testing.T) {
	lines := sourceText(Source([]byte(strings.Repeat("a", maxSource+10)), 80))
	if got := lines[len(lines)-1]; got != "[10 more bytes are not shown]" {
		t.Errorf("last line is %q", got)
	}
}

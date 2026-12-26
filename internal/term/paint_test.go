package term

import (
	"strings"
	"testing"
)

func TestPaintStaysInsideTheScreen(t *testing.T) {
	out := string(Paint(5, 2, []Line{
		{Style: Bold, Text: "abcdefgh"},
		{Text: "ij"},
		{Text: "below"},
	}))
	for _, want := range []string{"\x1b[2J", "\x1b[1;1H\x1b[1mabcde\x1b[0m", "\x1b[2;1H\x1b[mij\x1b[0m"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q lacks %q", out, want)
		}
	}
	for _, unwanted := range []string{"abcdef", "below", "\n"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q has %q", out, unwanted)
		}
	}
	Paint(-1, -1, []Line{{Text: "x"}})
}

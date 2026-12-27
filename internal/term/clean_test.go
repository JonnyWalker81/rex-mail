package term

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPrintDropsAPlaceholderWhereverItIsInACluster(t *testing.T) {
	screen := NewScreen(Size{Columns: 20, Rows: 1})
	// A prepended mark joins the cluster ahead of the placeholder.
	screen.All().Print(0, 0, Span{Text: "a\u0600\U0010EEEE\u0305b"})
	for x := range 20 {
		if g := screen.Cell(x, 0).Grapheme; strings.ContainsRune(g, placeholder) {
			t.Errorf("cell %d holds %+q", x, g)
		}
	}
}

func TestPrintLimitsWhatOneCellHolds(t *testing.T) {
	screen := NewScreen(Size{Columns: 20, Rows: 1})
	screen.All().Print(0, 0, Span{Text: "a" + strings.Repeat("\u0301", 5000) + "b"})
	if n := utf8.RuneCountInString(screen.Cell(0, 0).Grapheme); n > 40 {
		t.Errorf("one cell holds %d runes", n)
	}
	if got := screen.Cell(1, 0).Grapheme; got != "b" {
		t.Errorf("the next cell holds %+q", got)
	}
}

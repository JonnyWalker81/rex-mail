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
		if g := screen.Cell(x, 0).Content; strings.ContainsRune(g, placeholder) {
			t.Errorf("cell %d holds %+q", x, g)
		}
	}
}

func TestPrintLimitsWhatOneCellHolds(t *testing.T) {
	screen := NewScreen(Size{Columns: 20, Rows: 1})
	screen.All().Print(0, 0, Span{Text: "a" + strings.Repeat("\u0301", 5000) + "b"})
	if n := utf8.RuneCountInString(screen.Cell(0, 0).Content); n > 40 {
		t.Errorf("one cell holds %d runes", n)
	}
	if got := screen.Cell(1, 0).Content; got != "b" {
		t.Errorf("the next cell holds %+q", got)
	}
}

// Scripts join letters in ways that differ between rules for what is one
// character. Whichever is used, no letter goes missing.
func TestTextInAnyScriptIsDrawnWhole(t *testing.T) {
	for _, text := range []string{"क्षत्रिय नमस्ते हिन्दी विद्यार्थी", "বাংলা ক্ষমা", "สวัสดีครับ น้ำ", "안녕하세요 각", "السلام عليكم", "שָׁלוֹם", "தமிழ் ஸ்ரீ",
		"తెలుగు క్ష", "മലയാളം ക്ഷ", "မြန်မာ", "ខ្មែរ", "བོད་སྐད", "👨\u200d👩\u200d👧 👍🏽 🇩🇪🇫🇷 ❤\uFE0F 1\uFE0F\u20E3"} {
		s := NewScreen(Size{Columns: 60, Rows: 1})
		s.All().Print(0, 0, Span{Text: text})
		if got := s.Text(); got != text+"\n" {
			t.Errorf("drawn as %+q, want %+q", got, text)
		}
	}
}

package term

import (
	"strings"
	"testing"
)

func screenOf(columns int, lines ...string) *Screen {
	s := NewScreen(Size{Columns: columns, Rows: len(lines)})
	for y, line := range lines {
		s.All().Print(0, y, Span{Text: line})
	}
	return s
}

const (
	begin = "\x1b[?2026h"
	end   = "\x1b[?2026l"
	// A repaint also sets the terminal up: alternate screen, hidden cursor, no
	// wrapping, Kitty keys, SGR mouse, bracketed paste and focus events.
	repaint = begin + "\x1b[?1049h\x1b[?25l\x1b[?7l\x1b[=1u\x1b[?1000h\x1b[?1006h\x1b[?2004h\x1b[?1004h\x1b[0m\x1b[2J"
)

func TestRenderEmitsOnlyWhatChanged(t *testing.T) {
	var r Renderer
	first := string(r.Render(screenOf(10, "hello", "world")))
	if want := repaint + "\x1b[1;1Hhello\x1b[2;1Hworld" + end; first != want {
		t.Errorf("first frame\n got %q\nwant %q", first, want)
	}
	if out := r.Render(screenOf(10, "hello", "world")); out != nil {
		t.Errorf("the same screen rendered %q", out)
	}
	if got, want := string(r.Render(screenOf(10, "hello", "woXld"))), begin+"\x1b[2;3HX"+end; got != want {
		t.Errorf("one changed cell\n got %q\nwant %q", got, want)
	}
	// A cell that becomes blank is overwritten.
	if got, want := string(r.Render(screenOf(10, "hell", "woXld"))), begin+"\x1b[1;5H "+end; got != want {
		t.Errorf("one erased cell\n got %q\nwant %q", got, want)
	}
}

func TestRenderRepaintsAfterAResize(t *testing.T) {
	var r Renderer
	r.Render(screenOf(10, "hello"))
	want := repaint + "\x1b[1;1Hhello" + end
	if got := string(r.Render(screenOf(12, "hello"))); got != want {
		t.Errorf("after a new size got %q", got)
	}
	r.Reset()
	if got := string(r.Render(screenOf(12, "hello"))); got != want {
		t.Errorf("after a reset got %q", got)
	}
}

func TestWideAndCombinedGraphemesTakeTheRightCells(t *testing.T) {
	s := screenOf(8, "漢e\u0301👨\u200d👩\u200d👧x")
	if got, want := s.Text(), "漢e\u0301👨\u200d👩\u200d👧x\n"; got != want {
		t.Errorf("text %q", got)
	}
	// 2 + 1 + 2 cells come before the x.
	if got := s.Cell(5, 0).Content; got != "x" {
		t.Errorf("cell 5 has %q", got)
	}

	var r Renderer
	out := string(r.Render(s))
	want := "\x1b[1;1H漢\x1b[1;3He\u0301\x1b[1;4H👨\u200d👩\u200d👧\x1b[1;6Hx"
	if !strings.Contains(out, want) {
		t.Errorf("%q lacks %q", out, want)
	}
}

func TestOverwritingHalfAWideGraphemeBlanksTheOtherHalf(t *testing.T) {
	for column, want := range []string{"x c漢", " xc漢"} {
		s := screenOf(6, "漢c漢")
		s.All().Print(column, 0, Span{Text: "x"})
		if got := s.Text(); got != want+"\n" {
			t.Errorf("column %d: %q, want %q", column, got, want)
		}
	}

	var r Renderer
	r.Render(screenOf(4, "漢"))
	if got, want := string(r.Render(screenOf(4, "ab"))), begin+"\x1b[1;1Hab"+end; got != want {
		t.Errorf("narrow over wide\n got %q\nwant %q", got, want)
	}
	if got, want := string(r.Render(screenOf(4, "漢"))), begin+"\x1b[1;1H漢"+end; got != want {
		t.Errorf("wide over narrow\n got %q\nwant %q", got, want)
	}
}

func TestPrintIsClippedToItsRegion(t *testing.T) {
	s := screenOf(10, "..........", "..........")
	region := s.All().Sub(2, 1, Size{Columns: 4, Rows: 5})
	region.Print(0, 0, Span{Text: "abcdefgh"})
	region.Print(0, 1, Span{Text: "below"})
	if got, want := s.Text(), "..........\n..abcd....\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// A wide grapheme that does not fit leaves a blank cell, not half of itself.
	region.Print(0, 0, Span{Text: "abc漢"})
	if got, want := s.Text(), "..........\n..abc ....\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestStylesAndLinks(t *testing.T) {
	s := NewScreen(Size{Columns: 10, Rows: 1})
	s.All().Print(0, 0,
		Span{Text: "a", Style: Style{Bold: true, Inverse: true, FG: Palette(4), BG: RGB(1, 2, 3)}},
		Span{Text: "go", Link: "https://example.com/"},
		Span{Text: "z"})
	var r Renderer
	want := repaint + "\x1b[1;1H\x1b[0m\x1b[1;7;38;5;4;48;2;1;2;3ma" +
		"\x1b[0m\x1b]8;;https://example.com/\x1b\\go\x1b]8;;\x1b\\z" + end
	if got := string(r.Render(s)); got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestTextCannotSendTerminalCommands(t *testing.T) {
	s := NewScreen(Size{Columns: 40, Rows: 1})
	s.All().Print(0, 0,
		Span{Text: "a\x1b]0;pwned\a\r\n\u009bb\x9b\u202e"},
		Span{Text: "c", Link: "http://x/\x1b\\\x1b[2J"})
	var r Renderer
	got := string(r.Render(s))
	if want := repaint + "\x1b[1;1Ha]0;pwnedb\uFFFDc" + end; got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestTruncate(t *testing.T) {
	for _, tt := range []struct {
		in    string
		width int
		want  string
	}{
		{"subject", 7, "subject"},
		{"subject", 5, "subj…"},
		{"漢字漢字", 6, "漢字…"},
		{"subject", 0, ""},
	} {
		if got := Truncate(tt.in, tt.width); got != tt.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", tt.in, tt.width, got, tt.want)
		}
	}
}

func TestAWideGraphemeOverTheStartOfAnotherBlanksItsEnd(t *testing.T) {
	var r Renderer
	r.Render(screenOf(10, "0123456789"))
	s := NewScreen(Size{Columns: 10, Rows: 1})
	s.All().Print(1, 0, Span{Text: "漢abcdefg"})
	s.All().Sub(0, 0, Size{Columns: 2, Rows: 1}).Print(0, 0, Span{Text: "字"})
	if got, want := s.Text(), "字 abcdefg\n"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
	if got, want := string(r.Render(s)), begin+"\x1b[1;1H字\x1b[1;3H abcdefg"+end; got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestAPaletteColourIsNotTheRGBColourLikeIt(t *testing.T) {
	coloured := func(c Color) *Screen {
		s := NewScreen(Size{Columns: 2, Rows: 1})
		s.All().Print(0, 0, Span{Text: "x", Style: Style{FG: c}})
		return s
	}
	var r Renderer
	r.Render(coloured(Palette(3)))
	if out := string(r.Render(coloured(RGB(128, 128, 0)))); !strings.Contains(out, "38;2;128;128;0") {
		t.Errorf("got %q", out)
	}
}

package term

import (
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi/kitty"
)

// press is a key that types r, as Bubble Tea reports it.
func press(r rune) tea.Msg {
	k := tea.KeyPressMsg{Code: unicode.ToLower(r), Text: string(r)}
	if unicode.IsUpper(r) {
		k.ShiftedCode, k.Mod = r, tea.ModShift
	}
	return k
}

// named is any other key, or one that a modifier keeps from typing.
func named(code rune, mods ...tea.KeyMod) tea.Msg {
	k := tea.KeyPressMsg{Code: code}
	for _, m := range mods {
		k.Mod |= m
	}
	return k
}

// recorded is what each frame in testdata must decode to.
var recorded = map[string][]tea.Msg{
	"key j":                       {press('j')},
	"key G":                       {press('G')},
	"key ?":                       {press('?')},
	"key enter":                   {named(tea.KeyEnter)},
	"key tab":                     {named(tea.KeyTab)},
	"key shift+tab":               {named(tea.KeyTab, tea.ModShift)},
	"key esc":                     {named(tea.KeyEscape)},
	"key alt+esc":                 {named(tea.KeyEscape, tea.ModAlt)},
	"key ctrl+d":                  {named('d', tea.ModCtrl)},
	"key ctrl+u":                  {named('u', tea.ModCtrl)},
	"key alt+x":                   {named('x', tea.ModAlt)},
	"key super+k":                 {named('k', tea.ModSuper)},
	"key shift+enter":             {named(tea.KeyEnter, tea.ModShift)},
	"key ctrl+backspace":          {named(tea.KeyBackspace, tea.ModCtrl)},
	"key up":                      {named(tea.KeyUp)},
	"key down":                    {named(tea.KeyDown)},
	"key left":                    {named(tea.KeyLeft)},
	"key right":                   {named(tea.KeyRight)},
	"key ctrl+up":                 {named(tea.KeyUp, tea.ModCtrl)},
	"key home":                    {named(tea.KeyHome)},
	"key end":                     {named(tea.KeyEnd)},
	"key pageup":                  {named(tea.KeyPgUp)},
	"key pagedown":                {named(tea.KeyPgDown)},
	"key delete":                  {named(tea.KeyDelete)},
	"text":                        {press('é'), press('漢'), press('👍')},
	"legacy shift+tab":            {named(tea.KeyTab, tea.ModShift)},
	"legacy ctrl+d":               {named('d', tea.ModCtrl)},
	"legacy alt+x":                {named('x', tea.ModAlt)},
	"legacy backspace":            {named(tea.KeyBackspace)},
	"mouse left press":            {tea.MouseClickMsg{X: 6, Y: 1, Button: tea.MouseLeft}},
	"mouse left release":          {tea.MouseReleaseMsg{X: 6, Y: 1, Button: tea.MouseLeft}},
	"mouse middle press":          {tea.MouseClickMsg{Button: tea.MouseMiddle}},
	"mouse right press":           {tea.MouseClickMsg{Button: tea.MouseRight}},
	"mouse left drag (mode 1002)": {tea.MouseMotionMsg{X: 9, Y: 3, Button: tea.MouseLeft}},
	"mouse ctrl press":            {tea.MouseClickMsg{X: 6, Y: 1, Button: tea.MouseLeft, Mod: tea.ModCtrl}},
	"mouse alt press":             {tea.MouseClickMsg{X: 6, Y: 1, Button: tea.MouseLeft, Mod: tea.ModAlt}},
	"wheel up":                    {tea.MouseWheelMsg{X: 6, Y: 1, Button: tea.MouseWheelUp}},
	"wheel down":                  {tea.MouseWheelMsg{X: 6, Y: 1, Button: tea.MouseWheelDown}},
	"wheel right":                 {tea.MouseWheelMsg{X: 6, Y: 1, Button: tea.MouseWheelRight}},
	"wheel ctrl+up":               {tea.MouseWheelMsg{X: 6, Y: 1, Button: tea.MouseWheelUp, Mod: tea.ModCtrl}},
	"focus in":                    {tea.FocusMsg{}},
	"focus out":                   {tea.BlurMsg{}},
	"paste":                       {tea.PasteMsg{Content: "pa\nste"}},
	"graphics reply":              {uv.KittyGraphicsEvent{Options: kitty.Options{ID: 1}, Payload: []byte("OK")}},
	"kitty flags reply":           nil,
	"device attributes reply":     nil,
	"cursor position reply":       nil,
}

func TestDecodeRecordedRexInput(t *testing.T) {
	data, err := os.ReadFile("testdata/input-rex-1.1.0-preview.2.tsv")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, quoted, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		frame, err := strconv.Unquote(quoted)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want, ok := recorded[name]
		if !ok {
			t.Fatalf("no expectation for %q", name)
		}
		seen++

		var whole Decoder
		if got := whole.Feed([]byte(frame)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %q decoded to %#v, want %#v", name, frame, got, want)
		}
		// The same frame one byte at a time.
		var split Decoder
		var got []tea.Msg
		for i := range len(frame) {
			got = append(got, split.Feed([]byte{frame[i]})...)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: split, %q decoded to %#v, want %#v", name, frame, got, want)
		}
	}
	if seen != len(recorded) {
		t.Errorf("testdata has %d frames, want %d", seen, len(recorded))
	}
}

func TestDecodeSplitPaste(t *testing.T) {
	// Rex cuts a long paste into frames of 64 KiB, so it can break anywhere,
	// also inside the end marker.
	long := strings.Repeat("x", 70000) + "\x1b[20"
	input := "\x1b[200~" + long + "\x1b[201~j"
	want := []tea.Msg{tea.PasteMsg{Content: long}, press('j')}
	for _, cut := range []int{6, 65536, len(input) - 7, len(input) - 4, len(input) - 2} {
		var d Decoder
		got := d.Feed([]byte(input[:cut]))
		got = append(got, d.Feed([]byte(input[cut:]))...)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("cut at %d: %d events", cut, len(got))
		}
	}
}

func TestDecodeKeepsGoingAfterNoise(t *testing.T) {
	for name, noise := range map[string]string{
		"unknown control sequence":  "\x1b[12;34$y",
		"unknown function key":      "\x1bOP\x1b[15~",
		"key release":               "\x1b[97;1:3u",
		"keypad key":                "\x1b[57399u",
		"invalid UTF-8":             "\xff\xc3",
		"C1 control":                "\u009b",
		"mouse report cut short":    "\x1b[<0;7M",
		"motion without a button":   "\x1b[<35;7;2M",
		"operating system command":  "\x1b]11;rgb:0000/0000/0000\x07",
		"device control string":     "\x1bP>|Rex\x1b\\",
		"sequence broken off":       "\x1b[1;\x01",
		"string broken off":         "\x1b_Gi=1",
		"control sequence too long": "\x1b[" + strings.Repeat("1", 200),
		"string too long":           "\x1b_" + strings.Repeat("a", 5000),
	} {
		var d Decoder
		events := d.Feed([]byte(noise))
		events = append(events, d.Feed([]byte("\x1b[B"))...)
		if len(events) == 0 || !reflect.DeepEqual(events[len(events)-1], named(tea.KeyDown)) {
			t.Errorf("%s: the key after it was lost: %#v", name, events)
		}
		for _, ev := range events[:max(len(events)-1, 0)] {
			// A broken sequence may leave a control byte, but never typed text.
			// The release of a key is not a press of it.
			if _, ok := ev.(tea.KeyReleaseMsg); ok && name == "key release" {
				continue
			}
			if k, ok := ev.(tea.KeyPressMsg); !ok || k.Mod == 0 || k.Text != "" {
				t.Errorf("%s: made %#v", name, ev)
			}
		}
	}
}

func TestEscapeAtTheEndOfAFrameWaitsForTheRest(t *testing.T) {
	var d Decoder
	if got := d.Feed([]byte("\x1b")); got != nil {
		t.Fatalf("got %#v", got)
	}
	if got := d.Feed([]byte("[A")); !reflect.DeepEqual(got, []tea.Msg{named(tea.KeyUp)}) {
		t.Errorf("got %#v", got)
	}
	// A terminal without the Kitty protocol sends Escape twice as two bytes.
	if got := d.Feed([]byte("\x1b\x1b[B")); !reflect.DeepEqual(got, []tea.Msg{named(tea.KeyEscape), named(tea.KeyDown)}) {
		t.Errorf("got %#v", got)
	}
}

// What Ultraviolet would take for a key that types, or for a button, but that
// rex-mail never got as one.
func TestDecodeDropsWhatRexMailDoesNotRead(t *testing.T) {
	for name, frame := range map[string]string{
		"C0 above Ctrl+Z":            "\x1c\x1d\x1e\x1f",
		"C1 control":                 "\u0085",
		"character number too large": "\x1b[1114112u",
		"modifyOtherKeys":            "\x1b[27;1;121~",
		"modifyOtherKeys, from 0":    "\x1b[027;1;121~",
		"modifyOtherKeys, two parts": "\x1b[27:1;121~",
		"number over 31 bits":        "\x1b[2147483769u",
		"number that starts again":   "\x1b[2147483647121u",
		"number over 32 bits":        "\x1b[4294967417u",
		"modifiers over 31 bits":     "\x1b[121;2147483647u",
		"control character":          "\x1b[3u",
		"number of no key":           "\x1b[57353u",
		"mouse button over 8 bits":   "\x1b[<256;5;5M",
		"mouse report in parts":      "\x1b[<0:1:1M",
		"mouse report of nothing":    "\x1b[<;;M",
		"too long a control":         "\x1b[" + strings.Repeat("1", 70) + "y",
		"too long a string":          "\x1b]52;c;" + strings.Repeat("y", 5000) + "\a",
		"too long a graphics reply":  "\x1b_Gi=1;" + strings.Repeat("y", 5000) + "\x1b\\",
		"Win32 input":                "\x1b[89;21;121;1;0;1_",
		"parameters out of order":    "\x1b[<0;-1;2M",
		"mouse left of the screen":   "\x1b[<0;0;2M",
		"fourth mouse button":        "\x1b[<128;7;2M",
		"keypad digit":               "\x1b[57399u",
		"focus with a parameter":     "\x1b[5I",
	} {
		var whole, split Decoder
		msgs := whole.Feed([]byte(frame))
		for i := range len(frame) {
			msgs = append(msgs, split.Feed([]byte{frame[i]})...)
		}
		if len(msgs) != 0 {
			t.Errorf("%s: made %#v", name, msgs)
		}
	}
}

func TestDecodeLegacyControlBytes(t *testing.T) {
	var d Decoder
	want := []tea.Msg{named(tea.KeyEnter), named(tea.KeyBackspace), named(tea.KeyEnter, tea.ModAlt)}
	if got := d.Feed([]byte("\n\x08\x1b\n")); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v", got)
	}
}

func TestDecodeGraphicsReplyCutBeforeItsEnd(t *testing.T) {
	var d Decoder
	got := d.Feed([]byte("\x1b_Gi=1;OK\x1b"))
	got = append(got, d.Feed([]byte("\\"))...)
	if len(got) != 1 {
		t.Errorf("got %#v", got)
	}
}

// Text that a key is said to type is not asked for, and could be a "y" that
// nobody typed.
func TestDecodeTakesAKeyByItsNumberAlone(t *testing.T) {
	for frame, want := range map[string]tea.Msg{
		"\x1b[97;;121u":     press('a'),
		"\x1b[13;;121u":     named(tea.KeyEnter),
		"\x1b[97:121u":      press('a'),
		"\x1b[97;1:1;27u":   press('a'),
		"\x1b[5;0A":         named(tea.KeyUp),
		"\x1b[121;5:2u":     tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl, IsRepeat: true},
		"\x1b[121;1:3;121u": tea.KeyReleaseMsg{Code: 'y', Text: "y"},
	} {
		var d Decoder
		if got := d.Feed([]byte(frame)); !reflect.DeepEqual(got, []tea.Msg{want}) {
			t.Errorf("%q: %#v, want %#v", frame, got, want)
		}
	}
}

func TestDecodeTakesAnOddStartOfAPasteForOne(t *testing.T) {
	for _, start := range []string{"\x1b[200;300~", "\x1b[200;1:4~", "\x1b[200;5~", "\x1b[0200~"} {
		var d Decoder
		if got, want := d.Feed([]byte(start+"y\x1b[201~")), []tea.Msg{tea.PasteMsg{Content: "y"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %#v, want %#v", start, got, want)
		}
	}
}

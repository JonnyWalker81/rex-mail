package term

import (
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func press(r rune, mods ...Mods) Event {
	k := Key{Rune: r}
	for _, m := range mods {
		k.Mods |= m
	}
	return k
}

func named(code KeyCode, mods ...Mods) Event {
	k := Key{Code: code}
	for _, m := range mods {
		k.Mods |= m
	}
	return k
}

// recorded is what each frame in testdata must decode to.
var recorded = map[string][]Event{
	"key j":                       {press('j')},
	"key G":                       {press('G')},
	"key ?":                       {press('?')},
	"key enter":                   {named(KeyEnter)},
	"key tab":                     {named(KeyTab)},
	"key shift+tab":               {named(KeyTab, ModShift)},
	"key esc":                     {named(KeyEscape)},
	"key alt+esc":                 {named(KeyEscape, ModAlt)},
	"key ctrl+d":                  {press('d', ModCtrl)},
	"key ctrl+u":                  {press('u', ModCtrl)},
	"key alt+x":                   {press('x', ModAlt)},
	"key super+k":                 {press('k', ModSuper)},
	"key shift+enter":             {named(KeyEnter, ModShift)},
	"key ctrl+backspace":          {named(KeyBackspace, ModCtrl)},
	"key up":                      {named(KeyUp)},
	"key down":                    {named(KeyDown)},
	"key left":                    {named(KeyLeft)},
	"key right":                   {named(KeyRight)},
	"key ctrl+up":                 {named(KeyUp, ModCtrl)},
	"key home":                    {named(KeyHome)},
	"key end":                     {named(KeyEnd)},
	"key pageup":                  {named(KeyPageUp)},
	"key pagedown":                {named(KeyPageDown)},
	"key delete":                  {named(KeyDelete)},
	"text":                        {press('é'), press('漢'), press('👍')},
	"legacy shift+tab":            {named(KeyTab, ModShift)},
	"legacy ctrl+d":               {press('d', ModCtrl)},
	"legacy alt+x":                {press('x', ModAlt)},
	"legacy backspace":            {named(KeyBackspace)},
	"mouse left press":            {Mouse{Kind: MousePress, X: 6, Y: 1}},
	"mouse left release":          {Mouse{Kind: MouseRelease, X: 6, Y: 1}},
	"mouse middle press":          {Mouse{Button: ButtonMiddle}},
	"mouse right press":           {Mouse{Button: ButtonRight}},
	"mouse left drag (mode 1002)": {Mouse{Kind: MouseDrag, X: 9, Y: 3}},
	"mouse ctrl press":            {Mouse{X: 6, Y: 1, Mods: ModCtrl}},
	"mouse alt press":             {Mouse{X: 6, Y: 1, Mods: ModAlt}},
	"wheel up":                    {Wheel{X: 6, Y: 1, DY: -1}},
	"wheel down":                  {Wheel{X: 6, Y: 1, DY: 1}},
	"wheel right":                 {Wheel{X: 6, Y: 1, DX: 1}},
	"wheel ctrl+up":               {Wheel{X: 6, Y: 1, DY: -1, Mods: ModCtrl}},
	"focus in":                    {Focus{In: true}},
	"focus out":                   {Focus{}},
	"paste":                       {Paste{Text: "pa\nste"}},
	"graphics reply":              {GraphicsReply{Reply: "i=1;OK"}},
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
		var got []Event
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
	want := []Event{Paste{Text: long}, press('j')}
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
		if len(events) == 0 || events[len(events)-1] != named(KeyDown) {
			t.Errorf("%s: the key after it was lost: %#v", name, events)
		}
		for _, ev := range events[:max(len(events)-1, 0)] {
			// A broken sequence may leave a control byte, but never typed text.
			if k, ok := ev.(Key); !ok || k.Mods == 0 {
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
	if got := d.Feed([]byte("[A")); !reflect.DeepEqual(got, []Event{named(KeyUp)}) {
		t.Errorf("got %#v", got)
	}
	// A terminal without the Kitty protocol sends Escape twice as two bytes.
	if got := d.Feed([]byte("\x1b\x1b[B")); !reflect.DeepEqual(got, []Event{named(KeyEscape), named(KeyDown)}) {
		t.Errorf("got %#v", got)
	}
}

package term

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// inputModes asks the terminal for the input that Decoder reads. Rex 1.1.0
// honours each of these.
const inputModes = "\x1b[=1u" + // Kitty keyboard, disambiguate: Escape, Ctrl and Alt keys cannot be mistaken for other sequences
	"\x1b[?1000h\x1b[?1006h" + // mouse buttons and wheel, with SGR coordinates that have no size limit
	"\x1b[?2004h" + // bracketed paste, so that pasted text is not run as keys
	"\x1b[?1004h" // focus changes

// Event is one thing that the user or the terminal did.
type Event interface{ event() }

// Mods are the modifier keys held during an event.
type Mods uint8

// The bits are the Kitty keyboard protocol's.
const (
	ModShift Mods = 1 << iota
	ModAlt
	ModCtrl
	ModSuper
)

// KeyCode says which key was pressed.
type KeyCode uint8

const (
	KeyRune KeyCode = iota // a key that types Key.Rune
	KeyEnter
	KeyTab
	KeyBackspace
	KeyEscape
	KeyUp
	KeyDown
	KeyRight
	KeyLeft
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyDelete
)

// Key is a key press. Shift is part of Rune for a key that types, so "G" has no
// modifiers.
type Key struct {
	Code KeyCode
	Rune rune
	Mods Mods
}

// MouseKind says what a mouse button did.
type MouseKind uint8

const (
	MousePress MouseKind = iota
	MouseRelease
	MouseDrag
)

// Button is a mouse button.
type Button uint8

const (
	ButtonLeft Button = iota
	ButtonMiddle
	ButtonRight
)

// Mouse is a button event at column X of row Y, both counted from 0.
type Mouse struct {
	Kind   MouseKind
	X, Y   int
	Button Button
	Mods   Mods
}

// Wheel is one notch of the wheel over a cell. DY is -1 up and 1 down, DX is -1
// left and 1 right.
type Wheel struct {
	X, Y, DX, DY int
	Mods         Mods
}

// Paste is text that the user pasted.
type Paste struct{ Text string }

// Focus says that the terminal gained or lost the keyboard.
type Focus struct{ In bool }

// GraphicsReply is the terminal's answer to a graphics command, such as
// "i=1;OK".
type GraphicsReply struct{ Reply string }

func (Key) event()           {}
func (Mouse) event()         {}
func (Wheel) event()         {}
func (Paste) event()         {}
func (Focus) event()         {}
func (GraphicsReply) event() {}

const (
	pasteStart = 200
	pasteEnd   = "\x1b[201~"

	// A longer control or string sequence is noise that lost its end.
	maxControl = 64
	maxString  = 4096
)

// Decoder turns a terminal's input bytes into events. A sequence may be split
// between calls. Sequences that it does not know are dropped.
//
// An Escape byte at the end of a call is held until the next one, because it
// may start a sequence. Under the Kitty keyboard protocol the Escape key sends
// a whole sequence of its own, so nothing that a user types waits.
type Decoder struct {
	pending []byte
	pasting bool
	paste   []byte
}

// Feed returns the events that data completes.
func (d *Decoder) Feed(data []byte) []Event {
	buf := append(d.pending, data...)
	var events []Event
	for len(buf) > 0 {
		n, ev := d.next(buf)
		if n == 0 {
			break
		}
		buf = buf[n:]
		if ev != nil {
			events = append(events, ev)
		}
	}
	d.pending = bytes.Clone(buf)
	return events
}

// next reads from the start of b. It returns how many bytes it used, which is 0
// if b is not complete yet, and the event that they make, if any.
func (d *Decoder) next(b []byte) (int, Event) {
	if d.pasting {
		return d.nextPaste(b)
	}
	if b[0] != 0x1b {
		return text(b)
	}
	if len(b) == 1 {
		return 0, nil
	}
	switch b[1] {
	case '[':
		return d.control(b)
	case 'O':
		return singleShift(b)
	case '_', 'P', ']', '^', 'X':
		return stringSequence(b)
	case 0x1b:
		return 1, Key{Code: KeyEscape}
	}
	// Without the Kitty protocol, Alt puts an Escape before the key.
	n, ev := text(b[1:])
	if n == 0 {
		return 0, nil
	}
	if key, ok := ev.(Key); ok {
		key.Mods |= ModAlt
		ev = key
	}
	return 1 + n, ev
}

func (d *Decoder) nextPaste(b []byte) (int, Event) {
	if i := bytes.Index(b, []byte(pasteEnd)); i >= 0 {
		text := string(append(d.paste, b[:i]...))
		d.pasting, d.paste = false, nil
		return i + len(pasteEnd), Paste{Text: text}
	}
	// Keep back what may be the start of the end marker.
	n := len(b)
	for k := min(n, len(pasteEnd)-1); k > 0; k-- {
		if strings.HasPrefix(pasteEnd, string(b[len(b)-k:])) {
			n -= k
			break
		}
	}
	d.paste = append(d.paste, b[:n]...)
	return n, nil
}

// text reads one character that is not part of an escape sequence.
func text(b []byte) (int, Event) {
	switch c := b[0]; {
	case c == '\r' || c == '\n':
		return 1, Key{Code: KeyEnter}
	case c == '\t':
		return 1, Key{Code: KeyTab}
	case c == 0x08 || c == 0x7f:
		return 1, Key{Code: KeyBackspace}
	case c == 0:
		return 1, Key{Rune: ' ', Mods: ModCtrl}
	case c <= 26:
		return 1, Key{Rune: 'a' + rune(c-1), Mods: ModCtrl}
	}
	if !utf8.FullRune(b) {
		return 0, nil
	}
	r, size := utf8.DecodeRune(b)
	if unicode.IsControl(r) || r == utf8.RuneError && size == 1 {
		return size, nil
	}
	return size, Key{Rune: r}
}

// control reads a CSI sequence: "ESC [", parameters, then one final byte.
func (d *Decoder) control(b []byte) (int, Event) {
	end := 2
	for end < len(b) && b[end] >= 0x20 && b[end] < 0x40 {
		end++
	}
	switch {
	case end > maxControl:
		return end, nil
	case end == len(b):
		return 0, nil
	case b[end] < 0x40 || b[end] > 0x7e:
		return end, nil // broken off; read b[end] afresh
	}
	params, final := string(b[2:end]), b[end]
	n := end + 1

	if rest, ok := strings.CutPrefix(params, "<"); ok && (final == 'M' || final == 'm') {
		return n, mouse(rest, final == 'm')
	}
	// Other private sequences are the terminal's replies to queries.
	if strings.ContainsAny(params, "<=>? !\"#$%&'()*+,-./") {
		return n, nil
	}
	// A parameter may have ":" parts after its value; only the value counts,
	// except for the event type that follows the modifiers.
	fields := strings.Split(params, ";")
	number := func(i int) int {
		if i >= len(fields) {
			return 0
		}
		value, _, _ := strings.Cut(fields[i], ":")
		v, _ := strconv.Atoi(value)
		return v
	}
	var mods Mods
	if m := number(1); m > 0 {
		mods = Mods(m-1) & (ModShift | ModAlt | ModCtrl | ModSuper) // the rest are lock keys
	}
	key := func(code KeyCode) Event { return Key{Code: code, Mods: mods} }

	switch final {
	case 'I', 'O':
		if params == "" {
			return n, Focus{In: final == 'I'}
		}
	case 'A':
		return n, key(KeyUp)
	case 'B':
		return n, key(KeyDown)
	case 'C':
		return n, key(KeyRight)
	case 'D':
		return n, key(KeyLeft)
	case 'H':
		return n, key(KeyHome)
	case 'F':
		return n, key(KeyEnd)
	case 'Z':
		return n, Key{Code: KeyTab, Mods: ModShift}
	case '~':
		switch number(0) {
		case 1, 7:
			return n, key(KeyHome)
		case 4, 8:
			return n, key(KeyEnd)
		case 3:
			return n, key(KeyDelete)
		case 5:
			return n, key(KeyPageUp)
		case 6:
			return n, key(KeyPageDown)
		case pasteStart:
			d.pasting = true
		}
	case 'u':
		if len(fields) > 1 && strings.HasSuffix(fields[1], ":3") {
			return n, nil // a key release
		}
		return n, kittyKey(rune(number(0)), mods)
	}
	return n, nil
}

// kittyKey turns the key number of a "CSI number u" sequence into a key.
func kittyKey(code rune, mods Mods) Event {
	switch code {
	case 9:
		return Key{Code: KeyTab, Mods: mods}
	case 13:
		return Key{Code: KeyEnter, Mods: mods}
	case 27:
		return Key{Code: KeyEscape, Mods: mods}
	case 127:
		return Key{Code: KeyBackspace, Mods: mods}
	}
	// Private use numbers are keys that rex-mail has no use for.
	if !unicode.IsPrint(code) || unicode.Is(unicode.Co, code) {
		return nil
	}
	return Key{Rune: code, Mods: mods}
}

// mouse reads the "button;column;row" of an SGR mouse report.
func mouse(params string, release bool) Event {
	var v [3]int
	fields := strings.Split(params, ";")
	if len(fields) != len(v) {
		return nil
	}
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 0 {
			return nil
		}
		v[i] = n
	}
	code, x, y := v[0], v[1]-1, v[2]-1
	// Bits 4, 8 and 16 are Shift, Alt and Ctrl, in the order of Mods.
	mods := Mods(code>>2) & (ModShift | ModAlt | ModCtrl)
	low := code & 3
	switch {
	case x < 0 || y < 0 || code >= 128:
		return nil
	case code&64 != 0:
		step := [4][2]int{{0, -1}, {0, 1}, {-1, 0}, {1, 0}}[low]
		return Wheel{X: x, Y: y, DX: step[0], DY: step[1], Mods: mods}
	case low == 3:
		return nil // motion with no button held
	}
	kind := MousePress
	if code&32 != 0 {
		kind = MouseDrag
	}
	if release {
		kind = MouseRelease
	}
	return Mouse{Kind: kind, X: x, Y: y, Button: Button(low), Mods: mods}
}

// singleShift reads "ESC O x", which some terminals send for arrows.
func singleShift(b []byte) (int, Event) {
	if len(b) < 3 {
		return 0, nil
	}
	codes := map[byte]KeyCode{'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft, 'H': KeyHome, 'F': KeyEnd}
	if code, ok := codes[b[2]]; ok {
		return 3, Key{Code: code}
	}
	if b[2] == 0x1b {
		return 2, nil
	}
	return 3, nil
}

// stringSequence reads a sequence that ends with "ESC \", or BEL for OSC.
func stringSequence(b []byte) (int, Event) {
	for i := 2; i < len(b); i++ {
		switch {
		case b[i] == 0x07 && b[1] == ']':
			return i + 1, nil
		case b[i] != 0x1b:
			continue
		case i+1 == len(b):
			return 0, nil
		case b[i+1] != '\\':
			return i, nil // broken off by the next sequence
		}
		if reply, ok := bytes.CutPrefix(b[1:i], []byte("_G")); ok {
			return i + 2, GraphicsReply{Reply: string(reply)}
		}
		return i + 2, nil
	}
	if len(b) > maxString {
		return len(b), nil
	}
	return 0, nil
}

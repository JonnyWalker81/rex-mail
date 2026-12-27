package term

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// inputModes asks the terminal for the input that Decoder reads. Rex 1.1.0
// honours each of these.
const inputModes = "\x1b[=1u" + // Kitty keyboard, disambiguate: Escape, Ctrl and Alt keys cannot be mistaken for other sequences
	"\x1b[?1000h\x1b[?1006h" + // mouse buttons and wheel, with SGR coordinates that have no size limit
	"\x1b[?2004h" + // bracketed paste, so that pasted text is not run as keys
	"\x1b[?1004h" // focus changes

const (
	pasteStart = 200
	pasteEnd   = "\x1b[201~"

	// A longer control or string sequence is noise.
	maxControl = 64
	maxString  = 4096

	lockKeys = tea.ModCapsLock | tea.ModNumLock | tea.ModScrollLock
)

// Decoder turns a terminal's input bytes into Bubble Tea's messages. A sequence
// may be split between calls. Sequences that it does not know are dropped.
//
// An Escape byte at the end of a call is held until the next one, because it
// may start a sequence. Under the Kitty keyboard protocol the Escape key sends
// a whole sequence of its own, so nothing that a user types waits.
//
// It cuts the stream into sequences itself because Bubble Tea's reader takes
// half of one for keys after 50 ms.
type Decoder struct {
	events  uv.EventDecoder
	pending []byte
	pasting bool
	paste   []byte
}

// Feed returns the messages that data completes.
func (d *Decoder) Feed(data []byte) []tea.Msg {
	buf := append(d.pending, data...)
	var msgs []tea.Msg
	for len(buf) > 0 {
		n, msg := d.next(buf)
		if n == 0 {
			break
		}
		buf = buf[n:]
		if msg != nil {
			msgs = append(msgs, msg)
		}
	}
	if len(buf) > maxString || len(buf) > maxControl && buf[1] == '[' {
		buf = noise(buf)
	}
	d.pending = bytes.Clone(buf)
	return msgs
}

// next reads from the start of b. It returns how many bytes it used, which is 0
// if b is not complete yet, and the message that they make, if any.
func (d *Decoder) next(b []byte) (int, tea.Msg) {
	if d.pasting {
		return d.nextPaste(b)
	}
	if b[0] != 0x1b {
		return d.char(b)
	}
	if len(b) == 1 {
		return 0, nil
	}
	switch b[1] {
	case '[':
		return d.control(b)
	case 'O':
		// "ESC O x", which some terminals send for arrows.
		switch {
		case len(b) < 3:
			return 0, nil
		case b[2] == 0x1b:
			return 2, nil
		case strings.IndexByte("ABCDFH", b[2]) < 0:
			return 3, nil
		}
		return 3, d.decode(b[:3])
	case '_', 'P', ']', '^', 'X':
		return d.stringSequence(b)
	case 0x1b:
		return 1, tea.KeyPressMsg{Code: tea.KeyEscape}
	}
	// Without the Kitty protocol, Alt puts an Escape before the key.
	n, msg := d.char(b[1:])
	if n == 0 {
		return 0, nil
	}
	if key, ok := msg.(tea.KeyPressMsg); ok {
		key.Mod |= tea.ModAlt
		key.Text = ""
		msg = key
	}
	return 1 + n, msg
}

func (d *Decoder) nextPaste(b []byte) (int, tea.Msg) {
	if i := bytes.Index(b, []byte(pasteEnd)); i >= 0 {
		text := string(append(d.paste, b[:i]...))
		d.pasting, d.paste = false, nil
		return i + len(pasteEnd), tea.PasteMsg{Content: text}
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

// char reads one character that is not part of an escape sequence. It takes one
// rune at a time, so that where the stream is cut cannot change the keys.
func (d *Decoder) char(b []byte) (int, tea.Msg) {
	switch c := b[0]; {
	case c == '\n':
		return 1, d.decode([]byte{'\r'}) // and not Ctrl+J
	case c == 0x08:
		return 1, d.decode([]byte{0x7f}) // and not Ctrl+H
	case c >= 0x1c && c <= 0x1f:
		return 1, nil
	case c < utf8.RuneSelf:
		return 1, d.decode(b[:1])
	}
	if !utf8.FullRune(b) {
		return 0, nil
	}
	r, size := utf8.DecodeRune(b)
	if unicode.IsControl(r) || r == utf8.RuneError && size == 1 {
		return size, nil
	}
	return size, d.decode(b[:size])
}

// control reads a CSI sequence: "ESC [", parameters, then one final byte.
func (d *Decoder) control(b []byte) (int, tea.Msg) {
	end := 2
	for end < len(b) && b[end] >= 0x20 && b[end] < 0x40 {
		end++
	}
	switch {
	case end == len(b):
		return 0, nil
	case b[end] < 0x40 || b[end] > 0x7e:
		return end, nil // broken off; read b[end] afresh
	case end >= maxControl:
		return end + 1, nil
	}
	seq := plain(string(b[2:end]), b[end])
	if seq == "" {
		return end + 1, nil
	}
	return end + 1, d.decode([]byte(seq))
}

// plain writes a control sequence that rex-mail reads in its simplest form, with
// only the parameters that count, and returns "" for any other. Ultraviolet
// reads more than we ask the terminal for, and numbers that are too large as
// other numbers. A key that it makes up can send a mail.
func plain(params string, final byte) string {
	if mouse, ok := strings.CutPrefix(params, "<"); ok {
		button, x, y := -1, -1, -1
		if fields := strings.Split(mouse, ";"); len(fields) == 3 {
			button, x, y = number(fields[0]), number(fields[1]), number(fields[2])
		}
		if final != 'M' && final != 'm' || button < 0 || button > 127 || x < 1 || y < 1 {
			return ""
		}
		return fmt.Sprintf("\x1b[<%d;%d;%d%c", button, x, y, final)
	}
	if strings.Trim(params, "0123456789;:") != "" {
		return "" // the terminal's reply to a query
	}
	// A key is its number, and then its modifiers and what happened to it.
	fields := strings.Split(params, ";")
	first, _, _ := strings.Cut(fields[0], ":")
	key, held, event := number(first), 1, 1
	if key == pasteStart && final == '~' {
		return "\x1b[200~" // whatever else it says, for what follows is not typed
	}
	if len(fields) > 1 {
		mods, what, _ := strings.Cut(fields[1], ":")
		if mods != "" {
			held = number(mods)
		}
		if what != "" {
			event = number(what)
		}
	}
	if held < 0 || held > 256 || event < 0 || event > 3 {
		return ""
	}
	switch final {
	case 'I', 'O': // focus
		if params != "" {
			return ""
		}
		return "\x1b[" + string(final)
	case 'Z':
		return "\x1b[Z"
	case 'A', 'B', 'C', 'D', 'F', 'H':
		key = 1
	case '~':
		if key < 1 || key > 8 || key == 2 {
			return ""
		}
	case 'u':
		// The private use numbers are keys that rex-mail has no use for.
		if r := rune(key); r != '\t' && r != '\r' && r != 0x1b && r != 0x7f && (!unicode.IsPrint(r) || unicode.Is(unicode.Co, r)) {
			return ""
		}
	default:
		return ""
	}
	return fmt.Sprintf("\x1b[%d;%d:%d%c", key, max(held, 1), max(event, 1), final)
}

// number reads digits, and gives -1 for none and for more than a character can be.
func number(digits string) int {
	n, err := strconv.ParseUint(digits, 10, 32)
	if err != nil || n > unicode.MaxRune {
		return -1
	}
	return int(n)
}

// stringSequence reads a sequence that ends with "ESC \", or BEL for OSC. Of
// these only the terminal's reply to a graphics command says anything.
func (d *Decoder) stringSequence(b []byte) (int, tea.Msg) {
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
		if n := i + 2; bytes.HasPrefix(b, []byte("\x1b_G")) && n <= maxString {
			return n, d.decode(b[:n])
		}
		return i + 2, nil
	}
	return 0, nil
}

// noise is what to hold of a sequence that is too long and has not ended: one of
// its kind that says nothing, for what is still to come of it to end.
func noise(b []byte) []byte {
	short := "\x1bX"
	switch b[1] {
	case '[':
		short = "\x1b[!"
	case ']':
		short = "\x1b]"
	}
	if b[len(b)-1] == 0x1b {
		short += "\x1b"
	}
	return []byte(short)
}

// decode turns one whole sequence into its message, or nil if rex-mail has no
// use for it.
func (d *Decoder) decode(seq []byte) tea.Msg {
	_, event := d.events.Decode(seq)
	if mouse, ok := event.(uv.MouseEvent); ok && mouse.Mouse().Button == tea.MouseNone {
		return nil // motion with no button held
	}
	switch event := event.(type) {
	case uv.KeyPressEvent:
		event.Mod &^= lockKeys
		return tea.KeyPressMsg(event)
	case uv.KeyReleaseEvent:
		event.Mod &^= lockKeys
		return tea.KeyReleaseMsg(event)
	case uv.MouseClickEvent:
		return tea.MouseClickMsg(event)
	case uv.MouseReleaseEvent:
		return tea.MouseReleaseMsg(event)
	case uv.MouseMotionEvent:
		return tea.MouseMotionMsg(event)
	case uv.MouseWheelEvent:
		return tea.MouseWheelMsg(event)
	case uv.PasteStartEvent:
		d.pasting = true
	case uv.FocusEvent:
		return tea.FocusMsg(event)
	case uv.BlurEvent:
		return tea.BlurMsg(event)
	case uv.KittyGraphicsEvent:
		return event
	}
	return nil
}

package term

import (
	"bytes"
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
	pasteEnd = "\x1b[201~"

	// A longer control or string sequence is noise that lost its end.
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
	case end > maxControl:
		return end, nil
	case end == len(b):
		return 0, nil
	case b[end] < 0x40 || b[end] > 0x7e:
		return end, nil // broken off; read b[end] afresh
	}
	params, final := string(b[2:end]), b[end]
	n := end + 1

	// Ultraviolet knows more than what we ask the terminal for, and some of that
	// types: Windows keys, xterm's modifyOtherKeys, a mouse report of raw bytes.
	mouse, isMouse := strings.CutPrefix(params, "<")
	finals := "ABCDFHZu~"
	switch {
	case isMouse:
		params, finals = mouse, "Mm"
	case params == "":
		finals += "IO" // focus
	}
	if strings.IndexByte(finals, final) < 0 || strings.Trim(params, "0123456789;:") != "" ||
		final == '~' && strings.HasPrefix(params, "27;") {
		return n, nil
	}
	return n, d.decode(b[:n])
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
		if bytes.HasPrefix(b, []byte("\x1b_G")) {
			return i + 2, d.decode(b[:i+2])
		}
		return i + 2, nil
	}
	if len(b) > maxString {
		return len(b), nil
	}
	return 0, nil
}

// decode turns one whole sequence into its message, or nil if rex-mail has no
// use for it.
func (d *Decoder) decode(seq []byte) tea.Msg {
	_, event := d.events.Decode(seq)
	if mouse, ok := event.(uv.MouseEvent); ok {
		// No motion without a button, and no buttons past the third.
		if m := mouse.Mouse(); m.X < 0 || m.Y < 0 || m.Button == tea.MouseNone || m.Button > tea.MouseWheelRight {
			return nil
		}
	}
	switch event := event.(type) {
	case uv.KeyPressEvent:
		if !known(uv.Key(event)) {
			return nil
		}
		event.Mod &^= lockKeys
		return tea.KeyPressMsg(event)
	case uv.KeyReleaseEvent:
		if !known(uv.Key(event)) {
			return nil
		}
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

// known says whether k types something or is a named key that rex-mail reads.
// Function keys, the keypad's and the like are not.
func known(k uv.Key) bool {
	switch k.Code {
	case tea.KeyEnter, tea.KeyTab, tea.KeyBackspace, tea.KeyEscape, tea.KeyUp, tea.KeyDown, tea.KeyRight,
		tea.KeyLeft, tea.KeyHome, tea.KeyEnd, tea.KeyPgUp, tea.KeyPgDown, tea.KeyDelete:
		return true
	}
	// Ultraviolet's other special keys come after every character.
	return k.Code <= tea.KeyExtended && k.Code != utf8.RuneError && (k.Text != "" || unicode.IsPrint(k.Code))
}

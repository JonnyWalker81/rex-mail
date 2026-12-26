package render

import (
	"strings"
	"unicode"
)

// clean removes from text what must not reach a terminal or mislead its reader:
// control characters, characters that reorder or hide text, and the image
// placeholder. Line breaks and tabs become spaces.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		case r == '\u00AD', r == '\u034F', r == '\u200B', r >= '\u2060' && r <= '\u2064', r == '\uFEFF':
			return -1
		case r == '\U0010EEEE': // would show a part of an uploaded image
			return -1
		}
		return r
	}, s)
}

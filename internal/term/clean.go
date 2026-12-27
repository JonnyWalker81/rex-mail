package term

import (
	"strings"
	"unicode"
)

// Clean removes from s what must not reach a terminal or mislead the reader of
// it: control characters, characters that reorder or hide text, and the rune
// that shows part of an image. The zero width joiner and non-joiner stay, which
// emoji and several scripts need.
//
// A control character, line breaks and tabs among them, becomes replacement if
// that is not 0. Otherwise it is dropped, except that line breaks and tabs
// become spaces.
func Clean(s string, replacement rune) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), r == '\u2028', r == '\u2029':
			switch {
			case replacement != 0:
				return replacement
			case r == '\t', r == '\n', r == '\r', r == '\u2028', r == '\u2029':
				return ' '
			}
			return -1
		case unicode.Is(unicode.Bidi_Control, r), r == placeholder:
			return -1
		// Invisible: soft hyphen, joiners and fillers that take no cell.
		case r == '\u00AD', r == '\u034F', r == '\u180E', r == '\u200B',
			r >= '\u2060' && r <= '\u2064', r >= '\u206A' && r <= '\u206F', r == '\uFEFF':
			return -1
		}
		return r
	}, s)
}

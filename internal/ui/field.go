package ui

import (
	"unicode/utf8"

	"rex-mail/internal/term"
)

// field is a line of text being typed, split at the cursor.
type field struct{ before, after string }

func (f field) text() string { return f.before + f.after }

func (f field) insert(text string) field {
	f.before += text
	return f
}

func (f field) key(k term.Key) field {
	_, last := utf8.DecodeLastRuneInString(f.before)
	_, next := utf8.DecodeRuneInString(f.after)
	cut := len(f.before) - last
	switch {
	case k.Code == term.KeyBackspace:
		f.before = f.before[:cut]
	case k.Code == term.KeyLeft:
		f.before, f.after = f.before[:cut], f.before[cut:]+f.after
	case k.Code == term.KeyRight:
		f.before, f.after = f.before+f.after[:next], f.after[next:]
	case k.Mods == term.ModCtrl && k.Rune == 'u':
		f.before = ""
	case k.Code == term.KeyRune && k.Mods&(term.ModCtrl|term.ModAlt|term.ModSuper) == 0:
		f = f.insert(string(k.Rune))
	}
	return f
}

// view draws the line with its cursor, scrolled so that the cursor shows.
func (f field) view(r term.Region) {
	before := f.before
	for before != "" && term.Width(before) >= r.Size().Columns {
		_, first := utf8.DecodeRuneInString(before)
		before = before[first:]
	}
	at, rest := " ", ""
	if f.after != "" {
		_, next := utf8.DecodeRuneInString(f.after)
		at, rest = f.after[:next], f.after[next:]
	}
	r.Print(0, 0, term.Span{Text: before}, term.Span{Text: at, Style: term.Style{Inverse: true}}, term.Span{Text: rest})
}

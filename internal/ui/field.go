package ui

import (
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"rex-mail/internal/term"
)

// field is a line of text being typed, split at the cursor.
type field struct{ before, after string }

func (f field) text() string { return f.before + f.after }

func (f field) insert(text string) field {
	f.before += text
	return f
}

func (f field) key(k tea.KeyPressMsg) field {
	_, last := utf8.DecodeLastRuneInString(f.before)
	_, next := utf8.DecodeRuneInString(f.after)
	cut := len(f.before) - last
	switch {
	case k.Code == tea.KeyBackspace:
		f.before = f.before[:cut]
	case k.Code == tea.KeyLeft:
		f.before, f.after = f.before[:cut], f.before[cut:]+f.after
	case k.Code == tea.KeyRight:
		f.before, f.after = f.before+f.after[:next], f.after[next:]
	case k.Mod == tea.ModCtrl && k.Code == 'u':
		f.before = ""
	case k.Text != "" && k.Mod&chord == 0:
		f = f.insert(k.Text)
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

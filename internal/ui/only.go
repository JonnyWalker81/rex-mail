package ui

import (
	"slices"
	"strings"

	"rex-mail/internal/term"
)

// A block of one message, which pop-out makes, has the reader over all of it
// and no folders or list on screen. It still lists the folder, to hear of the
// message's flags and of its going.

// gone is that the server no longer has the message in the folder.
type gone struct{ folder string }

func (gone) status() {}

// Alone reports whether the block shows one message and nothing else, and that
// message's subject once it is known.
func (m Model) Alone() (subject string, ok bool) {
	return m.open.row.Subject, m.only != nil
}

// layout is where the panes are on a screen of size. The reader of one message
// has all of it.
func (m Model) layout(size term.Size) layout {
	if m.only == nil {
		return layoutFor(size)
	}
	all := rect{size: term.Size{Columns: size.Columns, Rows: max(size.Rows-1, 0)}}
	return layout{narrow: true, folders: all, list: all, reader: all}
}

// readerTop is how many rows are above the text in the reader. One message has
// its subject in its header and needs no title.
func (m Model) readerTop() int {
	if m.only != nil {
		return 0
	}
	return titleRows
}

func (m Model) keyAlone(k term.Key) (Model, []Cmd) {
	if delta, ok := scrollKey(k, m.height(PaneReader)); ok {
		return m.scrollReader(delta), nil
	}
	if k.Mods == term.ModCtrl && k.Rune == 'r' {
		if m.open.row.ID == "" {
			return m.goTo(Go{Place: *m.only})
		}
		return m.reload()
	}
	if k.Mods&(term.ModCtrl|term.ModAlt|term.ModSuper) != 0 {
		return m, nil
	}
	switch {
	case k.Code == term.KeyEscape || k.Rune == 'q':
		return m, []Cmd{CloseBlock{}}
	case k.Rune == '?':
		m.overlay = helpOverlay{}
	case m.open.row.ID == "" || m.moving():
	case k.Code == term.KeyDown || k.Rune == 'j':
		return m.scrollReader(1), nil
	case k.Code == term.KeyUp || k.Rune == 'k':
		return m.scrollReader(-1), nil
	case k.Code == term.KeyHome || k.Rune == 'g':
		return m.scrollReader(-farthest), nil
	case k.Code == term.KeyEnd || k.Rune == 'G':
		return m.scrollReader(farthest), nil
	case k.Code == term.KeyTab && len(m.links()) > 0:
		step := 1
		if k.Mods == term.ModShift {
			step = -1
		}
		return m.stepLink(step), nil
	case k.Code == term.KeyEnter || k.Rune == 'o':
		return m.openFocused()
	case k.Rune == 'y':
		return m.copyFocused()
	case k.Rune != 0 && strings.ContainsRune("vSi", k.Rune):
		return m.present(k.Rune)
	case k.Rune != 0 && strings.ContainsRune("usedm#", k.Rune):
		return m.triage(k.Rune)
	case k.Rune == 'A':
		return m.handoff()
	}
	return m, nil
}

// moving reports whether the message has been asked to be moved.
func (m Model) moving() bool {
	return slices.ContainsFunc(m.pending, func(c change) bool { _, ok := c.(Move); return ok })
}

// expunged reports whether a listing of the folder that would have the message
// does not.
func (m Model) expunged() bool {
	at := m.only.at()
	return !slices.ContainsFunc(m.rows, func(r Row) bool { return r.at() == at }) &&
		!m.unlisted(Row{UIDValidity: at.UIDValidity, UID: at.UID})
}

// lose takes the message off the screen for good.
func (m Model) lose() Model {
	name := m.only.Folder
	if i := slices.IndexFunc(m.folders, func(f Folder) bool { return f.Key == name }); i >= 0 {
		name = m.folders[i].Name
	}
	m.going, m.overlay, m.note = nil, nil, ""
	m.open = reader{state: gone{name}}
	return m
}

// failedAlone is failed where a block of one message differs.
func (m Model) failedAlone(msg Failed) (Model, []Cmd, bool) {
	switch msg.Cmd.(type) {
	case OpenPlace, OpenMessage, LoadFolder:
	default:
		return m, nil, false
	}
	switch {
	case msg.Gone:
		return m.lose(), nil, true
	case msg.Stale: // the account is set up anew
		next, cmds := m.goTo(Go{Place: *m.only})
		return next, cmds, true
	}
	if _, ok := msg.Cmd.(OpenPlace); ok {
		m.open.state = failed{msg.Text}
		return m, nil, true
	}
	return m, nil, false
}

// viewAbsent says why there is no message on screen.
func (m Model) viewAbsent(r term.Region) {
	width := r.Size().Columns - 2*margin
	state := m.open.state
	if _, broken := m.foldersState.(failed); state == nil && broken {
		state = m.foldersState
	}
	switch state := state.(type) {
	case gone:
		paragraph(r, margin, 0, width, "This message is no longer in "+state.folder+".", term.Style{})
	case failed:
		y := paragraph(r, margin, 0, width, state.reason, term.Style{})
		r.Print(margin, y+1, term.Span{Text: term.Truncate("Press ctrl+r to try again.", width), Style: dim})
	default:
		paragraph(r, margin, 0, width, m.loadingNote(), dim)
	}
}

// marks is the flags of the message, which no list is there to show.
func (m Model) marks() string {
	row, ok := m.target()
	if !ok {
		return ""
	}
	out := ""
	if row.Unread {
		out += "● unread  "
	}
	if row.Flagged {
		out += "★ flagged  "
	}
	return out
}

// aloneHelp is help for a block of one message.
var aloneHelp = []keyHelp{
	{"j k ↓ ↑  g G", "scroll, top, end"},
	{"ctrl+f/b d/u", "a page, half a page"},
	{"tab", "next link"},
	{"enter o  y", "open the link, copy it"},
	{"v  S  i", "picture, source, images"},
	{"u  s", "read or unread, flag or not"},
	{"e", "archive and close"},
	{"d #", "delete to Trash and close"},
	{"m", "move to a folder and close"},
	{"A", "hand to the agent"},
	{"q esc", "close"},
	{"click  wheel", "open a link, scroll"},
	{"ctrl+r  ?", "reload, close this help"},
}

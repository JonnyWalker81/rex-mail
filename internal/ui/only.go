package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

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

func (m Model) keyAlone(k tea.KeyPressMsg) (Model, []Cmd) {
	told := m.parting
	m.parting = false
	if delta, ok := scrollKey(k, m.height(PaneReader)); ok {
		return m.scrollReader(delta), nil
	}
	if reload := k.Mod == tea.ModCtrl && k.Code == 'r'; m.open.row.ID == "" && (reload || k.Mod == 0 && k.Text == "r") {
		return m.goTo(Go{Place: *m.only})
	} else if reload {
		return m.reload()
	}
	if k.Mod&chord != 0 {
		return m, nil
	}
	switch {
	case k.Code == tea.KeyEscape || k.Text == "q":
		if next := m.part(); next.parting && !told {
			return next, nil
		}
		return m, []Cmd{CloseBlock{}}
	case k.Text == "?":
		m.overlay = helpOverlay{}
	case k.Text == "z":
		return m.undoSend()
	case m.open.row.ID == "" || m.moving():
	case k.Code == tea.KeyDown || k.Text == "j":
		return m.scrollReader(1), nil
	case k.Code == tea.KeyUp || k.Text == "k":
		return m.scrollReader(-1), nil
	case k.Code == tea.KeyHome || k.Text == "g":
		return m.scrollReader(-farthest), nil
	case k.Code == tea.KeyEnd || k.Text == "G":
		return m.scrollReader(farthest), nil
	case k.Code == tea.KeyTab && len(m.links()) > 0:
		step := 1
		if k.Mod == tea.ModShift {
			step = -1
		}
		return m.stepLink(step), nil
	case k.Code == tea.KeyEnter || k.Text == "o":
		return m.openFocused()
	case k.Text == "y":
		return m.copyFocused()
	case k.Text == "f":
		return m.showHints(false)
	case len(k.Text) == 1 && strings.Contains("vSi", k.Text):
		return m.present(rune(k.Text[0]))
	case len(k.Text) == 1 && strings.Contains("usedm#", k.Text):
		return m.triage(rune(k.Text[0]))
	case k.Text == "r":
		return m.compose(ComposeReply)
	case k.Text == "R":
		return m.compose(ComposeReplyAll)
	case k.Text == "F":
		return m.compose(ComposeForward)
	case k.Text == "A":
		return m.handoff()
	}
	return m, nil
}

// whereListed says how to get at a draft that is not on screen. A block of one
// message does not list them.
func (m Model) whereListed() string {
	if m.only != nil {
		return "O in a full mail block lists it."
	}
	return "O lists it."
}

// part says where the drafts of the block stay when it closes, if it has one
// that is still being written.
func (m Model) part() Model {
	for _, o := range m.outbox {
		what := ""
		switch {
		case !o.Here:
		case o.State == OutgoingEditing:
			what = "The draft is still in its editor. "
		case o.State == OutgoingReview:
			what = "The draft is kept. "
		}
		if what != "" {
			m.note, m.parting = what+m.whereListed()+" q closes.", true
			return m
		}
	}
	return m
}

// leaveReview closes the review pane and leaves the draft as it is.
func (m Model) leaveReview() Model {
	m.overlay = nil
	if m.only != nil {
		return m.part()
	}
	return m
}

// movedAlone closes a block whose message has been moved, unless that would
// leave the user without word of a draft.
func (m Model) movedAlone() (Model, []Cmd) {
	if !m.part().parting {
		return m, []Cmd{CloseBlock{}}
	}
	m = m.lose()
	if m.overlay == nil {
		m = m.part()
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

// lose takes the message off the screen for good. An answer to it that is under
// review stays.
func (m Model) lose() Model {
	name := m.only.Folder
	if i := slices.IndexFunc(m.folders, func(f Folder) bool { return f.Key == name }); i >= 0 {
		name = m.folders[i].Name
	}
	m.going, m.note = nil, ""
	if _, reviewing := m.overlay.(reviewBox); !reviewing {
		m.overlay = nil
	}
	m.open = reader{state: gone{name}}
	return m
}

// failedAlone is failed where a block of one message differs.
func (m Model) failedAlone(msg Failed) (Model, []Cmd, bool) {
	switch msg.Cmd.(type) {
	case OpenPlace, OpenMessage, LoadFolder:
	case SetFlag, Move, Handoff, Compose:
		if !msg.Stale {
			return m, nil, false
		}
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
	if row.Answered {
		out += "↩ answered  "
	}
	return out
}

// aloneHelp is help for a block of one message.
var aloneHelp = []keyHelp{
	{"j k ↓ ↑  g G", "scroll, top, end"},
	{"ctrl+f/b d/u", "a page, half a page"},
	{"tab  f", "next link, label links"},
	{"enter o  y", "open the link, copy it"},
	{"v  S  i", "picture, source, images"},
	{"u  s", "read or unread, flag or not"},
	{"e", "archive and close"},
	{"d #", "delete to Trash and close"},
	{"m", "move to a folder and close"},
	{"r  R  F", "reply, all, forward"},
	{"z", "take back a send"},
	{"A", "hand to the agent"},
	{"q esc", "close"},
	{"click  wheel", "open a link, scroll"},
	{"ctrl+r  ?", "reload, close this help"},
}

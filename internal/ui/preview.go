package ui

import (
	"slices"
	"time"

	"rex-mail/internal/render"
)

// Where the panes are side by side, the selected message shows in the reader
// without being opened. If the user chose it, it is marked read once it has
// been looked at.

const (
	// previewDelay is how long the selection rests before its message is
	// fetched, so that holding a key does not fetch every one passed.
	previewDelay = 150 * time.Millisecond
	// dwell is how long a preview shows before its message counts as read.
	dwell = time.Second
	// recentMessages is how many fetched messages are kept, to go back and
	// forth without asking again.
	recentMessages = 8
)

// After asks for Msg to be given to Update once Delay has passed.
type After struct {
	Delay time.Duration
	Msg   Msg
}

func (After) cmd() {}

// Settled says that the selection has rested, and Dwelt that its preview has
// been up long enough. Each is stale unless Seq is that of the selection.
type (
	Settled struct{ Seq int }
	Dwelt   struct{ Seq int }
)

func (Settled) msg() {}
func (Dwelt) msg()   {}

// glance is the selected message while it can be previewed, and how far it has
// come towards being read.
type glance struct {
	id    MessageID // "" is none
	seq   int       // counts the selections
	stage stage
}

type stage uint8

const (
	moving  stage = iota // not yet rested on
	rested               // its preview is wanted
	showing              // the user chose it, and its dwell is running or over
)

// fetchedMail is a message as the server gave it.
type fetchedMail struct {
	folder FolderID
	id     MessageID
	mail   render.Mail
	raw    []byte
}

// previews reports whether the reader is on screen beside the list.
func (m Model) previews() bool { return !layoutFor(m.size).narrow }

// selected is the message that the list's selection is on.
func (m Model) selected() (Row, bool) {
	rows := m.shown().rows
	if m.message.selected >= len(rows) {
		return Row{}, false
	}
	return rows[m.message.selected], true
}

// watchSelection starts the delays that follow a selection.
func (m Model) watchSelection() (Model, []Cmd) {
	row, ok := m.selected()
	if ok && row.ID != m.keptUnread {
		m.keptUnread = ""
	}
	if !m.previews() || m.focus == PaneFolders {
		row.ID = ""
	}
	switch {
	case row.ID != m.glance.id:
		m.glance = glance{id: row.ID, seq: m.glance.seq + 1}
		if row.ID != "" {
			return m, []Cmd{After{previewDelay, Settled{m.glance.seq}}}
		}
	case m.glance.stage == rested && m.message.by == byUser && m.open.row.ID == row.ID && len(m.open.page.lines) > 0:
		m.glance.stage = showing
		return m, []Cmd{After{dwell, Dwelt{m.glance.seq}}}
	}
	return m, nil
}

func (m Model) settled(msg Settled) (Model, []Cmd) {
	if msg.Seq != m.glance.seq {
		return m, nil
	}
	m.glance.stage = rested
	// The reader is left alone while it has the keys.
	if m.focus != PaneList {
		return m, nil
	}
	return m.peek()
}

func (m Model) dwelt(msg Dwelt) (Model, []Cmd) {
	row, ok := m.selected()
	if msg.Seq != m.glance.seq || !ok || row.ID != m.open.row.ID || row.ID == m.keptUnread || !row.Unread {
		return m, nil
	}
	return m.ask(SetFlag{Folder: m.current(), ID: row.ID, Flag: FlagRead, On: true})
}

// peek puts the selected message in the reader, and asks for it unless it was
// fetched of late.
func (m Model) peek() (Model, []Cmd) {
	row, ok := m.selected()
	if _, broken := m.open.state.(failed); !ok || row.ID == m.open.row.ID && !broken {
		return m, nil
	}
	m.open = reader{row: row, state: loading{}}
	i := slices.IndexFunc(m.recent, func(f fetchedMail) bool { return f.folder == m.current() && f.id == row.ID })
	if i < 0 {
		return m, []Cmd{OpenMessage{Folder: m.current(), ID: row.ID}}
	}
	m.open.mail, m.open.raw, m.open.state = &m.recent[i].mail, m.recent[i].raw, nil
	return m, nil
}

// remember keeps a fetched message among the recent ones.
func (m Model) remember(msg MessageLoaded) Model {
	recent := slices.DeleteFunc(slices.Clone(m.recent), func(f fetchedMail) bool { return f.folder == msg.Folder && f.id == msg.ID })
	recent = append(recent, fetchedMail{msg.Folder, msg.ID, msg.Mail, msg.Raw})
	m.recent = recent[max(len(recent)-recentMessages, 0):]
	return m
}

package ui

import (
	"slices"
	"time"

	"rex-mail/internal/render"
)

// Where the panes are side by side, the selected message shows in the reader
// without being opened.

const (
	// previewDelay is how long the selection rests before its message is
	// fetched, so that holding a key does not fetch every one passed.
	previewDelay = 150 * time.Millisecond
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

// Settled says that the selection has rested. It is stale unless Seq is that of
// the selection.
type Settled struct{ Seq int }

func (Settled) msg() {}

// glance is the selected message while it can be previewed.
type glance struct {
	id  MessageID // "" is none
	seq int       // counts the selections
}

// fetchedMail is a message as the server gave it.
type fetchedMail struct {
	folder FolderID
	id     MessageID
	mail   render.Mail
	raw    []byte
}

// previews reports whether the reader is on screen beside the list.
func (m Model) previews() bool { return !m.layout(m.size).narrow }

// selected is the message that the list's selection is on.
func (m Model) selected() (Row, bool) {
	rows := m.shown().rows
	if m.message.selected >= len(rows) {
		return Row{}, false
	}
	return rows[m.message.selected], true
}

// watchSelection starts the delay before a selection is previewed.
func (m Model) watchSelection() (Model, []Cmd) {
	row, ok := m.selected()
	if ok && row.ID != m.keptUnread {
		m.keptUnread = ""
	}
	if !m.previews() || m.focus == PaneFolders {
		row.ID = ""
	}
	if row.ID == m.glance.id {
		return m, nil
	}
	m.glance = glance{id: row.ID, seq: m.glance.seq + 1}
	if row.ID == "" {
		return m, nil
	}
	return m, []Cmd{After{previewDelay, Settled{m.glance.seq}}}
}

func (m Model) settled(msg Settled) (Model, []Cmd) {
	// The reader is left alone while it has the keys.
	if msg.Seq != m.glance.seq || m.focus != PaneList {
		return m, nil
	}
	return m.peek()
}

// peek puts the selected message in the reader, and asks for it unless it was
// fetched of late.
func (m Model) peek() (Model, []Cmd) {
	row, ok := m.selected()
	if !ok {
		return m, nil
	}
	return m.read(row)
}

// read is peek for a message that need not be the selected one.
func (m Model) read(row Row) (Model, []Cmd) {
	if _, broken := m.open.state.(failed); row.ID == m.open.row.ID && !broken {
		return m, nil
	}
	if m.chosen != row.ID {
		m.chosen = ""
	}
	// Reading it again after a failure does not make it one that was read.
	wasRead := !row.Unread && (row.ID != m.open.row.ID || m.open.wasRead)
	m.open = reader{row: row, state: loading{}, wasRead: wasRead}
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

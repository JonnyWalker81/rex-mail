package ui

import (
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// A change is shown at once, over what the server last said, and stays pending
// until the server answers. If it was made it becomes part of what the server
// said, and if not it is dropped, which undoes it.

// contents is the folders and the listed messages.
type contents struct {
	folders []Folder
	listed  FolderID // whose messages rows are
	rows    []Row
	total   int
}

// change is a Cmd that alters mail, and apply is what it does. apply does not
// write into the slices it is given.
type change interface {
	Cmd
	apply(contents) contents
}

func (c contents) index(folder FolderID, id MessageID) int {
	if folder != c.listed {
		return -1
	}
	return indexRow(c.rows, id)
}

// counted adds delta to the unread count of a folder.
func counted(folders []Folder, id FolderID, delta int) []Folder {
	folders = slices.Clone(folders)
	for i := range folders {
		if folders[i].ID == id {
			folders[i].Unread = max(folders[i].Unread+delta, 0)
		}
	}
	return folders
}

func (s SetFlag) apply(c contents) contents {
	if i := c.index(s.Folder, s.ID); i >= 0 {
		row := c.rows[i]
		switch s.Flag {
		case FlagRead:
			if row.Unread != s.On {
				return c // it is as wanted, and counted so
			}
			row.Unread = !s.On
		case FlagStar:
			row.Flagged = s.On
		}
		c.rows = slices.Clone(c.rows)
		c.rows[i] = row
	}
	if s.Flag == FlagRead {
		delta := 1
		if s.On {
			delta = -1
		}
		c.folders = counted(c.folders, s.Folder, delta)
	}
	return c
}

func (mv Move) apply(c contents) contents {
	unread := mv.Unread
	if i := c.index(mv.Folder, mv.ID); i >= 0 {
		unread = c.rows[i].Unread
		c.rows = slices.Delete(slices.Clone(c.rows), i, i+1)
		c.total--
	}
	if !unread {
		return c
	}
	c.folders = counted(c.folders, mv.Folder, -1)
	// A folder of all mail holds the message already.
	if slices.ContainsFunc(c.folders, func(f Folder) bool { return f.ID == mv.Dest && f.Role != RoleAll }) {
		c.folders = counted(c.folders, mv.Dest, 1)
	}
	return c
}

// said is the mail as the server last had it.
func (m Model) said() contents {
	return contents{folders: m.folders, listed: m.current(), rows: m.rows, total: m.total}
}

// shown is the mail as it is on screen, with the pending changes made.
func (m Model) shown() contents {
	c := m.said()
	for _, pending := range m.pending {
		c = pending.apply(c)
	}
	return c
}

// settle takes cmd off the pending changes. made says that the server did it.
func (m Model) settle(cmd Cmd, made bool) Model {
	i := slices.IndexFunc(m.pending, func(c change) bool { return c == cmd })
	if i < 0 {
		return m // asked for before the screen was cleared
	}
	if made {
		c := m.pending[i].apply(m.said())
		m.folders, m.rows, m.total = c.folders, c.rows, c.total
	}
	m.pending = slices.Delete(slices.Clone(m.pending), i, i+1)
	if flag, ok := cmd.(SetFlag); ok && !made {
		flag.On = !flag.On
		m.open.row = m.open.row.with(flag)
	}
	return m
}

// with is the row after a change of a flag, if it is of its message.
func (r Row) with(flag SetFlag) Row {
	switch {
	case r.ID != flag.ID:
	case flag.Flag == FlagRead:
		r.Unread = !flag.On
	case flag.Flag == FlagStar:
		r.Flagged = flag.On
	}
	return r
}

// ask shows a change and asks the server to make it.
func (m Model) ask(c change) (Model, []Cmd) {
	m.pending = append(slices.Clip(m.pending), c)
	// A block of one message keeps it on screen until the server has moved it.
	if mv, ok := c.(Move); ok && mv.ID == m.open.row.ID && m.only == nil {
		m.open, m.chosen = reader{}, ""
		m.focus = min(m.focus, PaneList)
	}
	if flag, ok := c.(SetFlag); ok {
		m.open.row = m.open.row.with(flag)
	}
	return m, []Cmd{c}
}

// target is the message that a triage key acts on: the one being read when the
// reader is focused, and else the one selected in the list.
func (m Model) target() (Row, bool) {
	rows := m.shown().rows
	switch {
	case m.focus == PaneList && m.message.selected < len(rows):
		return rows[m.message.selected], true
	case m.focus == PaneReader:
		if i := indexRow(rows, m.open.row.ID); i >= 0 {
			return rows[i], true
		}
		return m.open.row, m.open.row.ID != "" && m.unlisted(m.open.row)
	}
	return Row{}, false
}

// unlisted reports whether row, which is not in the list, may be in the folder
// all the same: the list has not come, or does not go that far down.
func (m Model) unlisted(row Row) bool {
	c := m.shown()
	if len(c.rows) == 0 {
		return m.listing
	}
	last := c.rows[len(c.rows)-1]
	return len(c.rows) < c.total && last.UIDValidity == row.UIDValidity && last.UID > row.UID
}

func (m Model) triage(key rune) (Model, []Cmd) {
	row, ok := m.target()
	if !ok {
		return m, nil
	}
	folder := m.current()
	switch key {
	case 'u':
		if !row.Unread {
			m.keptUnread = row.ID
		}
		return m.ask(SetFlag{Folder: folder, ID: row.ID, Flag: FlagRead, On: row.Unread})
	case 's':
		if row.ID == m.open.row.ID {
			m.open.chosen = true
		}
		var read []Cmd
		if selected, ok := m.selected(); ok && selected.ID == row.ID {
			m, read = m.markRead()
		}
		m, flag := m.ask(SetFlag{Folder: folder, ID: row.ID, Flag: FlagStar, On: !row.Flagged})
		return m, append(flag, read...)
	case 'm':
		m.overlay = picker{folder: folder, row: row}
		return m, nil
	case 'e':
		return m.moveToRole(row, "This account has no archive folder.", "Already in the archive.", RoleArchive, RoleAll)
	default:
		return m.moveToRole(row, "This account has no Trash folder, so nothing was deleted.",
			"Already in Trash. rex-mail does not delete for good.", RoleTrash)
	}
}

// moveToRole moves row to the first folder that has the first of roles that any
// folder has.
func (m Model) moveToRole(row Row, none, there string, roles ...Role) (Model, []Cmd) {
	for _, role := range roles {
		i := slices.IndexFunc(m.folders, func(f Folder) bool { return f.Role == role })
		if i < 0 {
			continue
		}
		if m.folders[i].ID == m.current() {
			m.note = there
			return m, nil
		}
		return m.ask(Move{Folder: m.current(), ID: row.ID, Dest: m.folders[i].ID, Unread: row.Unread})
	}
	m.note = none
	return m, nil
}

// picker is the box that asks which folder to move a message to.
type picker struct {
	folder   FolderID // the one the message is in
	row      Row
	filter   string
	selected int // of the choices
}

// choices is the folders that match what has been typed.
func (m Model) choices(p picker) []Folder {
	var out []Folder
	for _, f := range m.folders {
		if f.ID != p.folder && strings.Contains(strings.ToLower(f.Name), strings.ToLower(p.filter)) {
			out = append(out, f)
		}
	}
	return out
}

func (m Model) pick(p picker, k tea.KeyPressMsg) (Model, []Cmd) {
	choices := m.choices(p)
	switch {
	case k.Code == tea.KeyEscape:
		m.overlay = nil
		return m, nil
	case k.Code == tea.KeyEnter:
		if p.selected >= len(choices) {
			return m, nil
		}
		m.overlay = nil
		return m.ask(Move{Folder: p.folder, ID: p.row.ID, Dest: choices[p.selected].ID, Unread: p.row.Unread})
	case k.Code == tea.KeyDown || k.Mod == tea.ModCtrl && k.Code == 'n':
		p.selected = max(min(p.selected+1, len(choices)-1), 0)
	case k.Code == tea.KeyUp || k.Mod == tea.ModCtrl && k.Code == 'p':
		p.selected = max(p.selected-1, 0)
	case k.Code == tea.KeyBackspace:
		_, size := utf8.DecodeLastRuneInString(p.filter)
		p.filter, p.selected = p.filter[:len(p.filter)-size], 0
	case k.Text != "" && k.Mod&chord == 0:
		p.filter, p.selected = p.filter+k.Text, 0
	}
	m.overlay = p
	return m, nil
}

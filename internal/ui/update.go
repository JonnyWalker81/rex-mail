package ui

import (
	"slices"

	"rex-mail/internal/term"
)

const (
	wheelLines = 3
	// farthest moves to the end of anything.
	farthest = 1 << 30
)

// Update returns the screen after msg, and what to fetch for it. It does not
// change m.
func Update(m Model, msg Msg) (Model, []Cmd) {
	switch msg := msg.(type) {
	case Resized:
		m.size = msg.Size
		return m.fit(), nil
	case Input:
		switch ev := msg.Event.(type) {
		case term.Key:
			return m.key(ev)
		case term.Mouse:
			return m.click(ev)
		case term.Wheel:
			return m.wheel(ev), nil
		}
	case FoldersLoaded:
		return m.foldersLoaded(msg.Folders)
	case FolderLoaded:
		return m.folderLoaded(msg), nil
	case MessageLoaded:
		if msg.Folder == m.current() && msg.ID == m.open.row.ID {
			m.open.body, m.open.loading = msg.Body, false
		}
	case Failed:
		return m.failed(msg), nil
	}
	return m, nil
}

// current is the folder whose messages are listed, or "" before there is one.
func (m Model) current() FolderID {
	if m.folder.selected >= len(m.folders) {
		return ""
	}
	return m.folders[m.folder.selected].ID
}

// height is how many items or lines of a pane are on screen.
func (m Model) height(p Pane) int {
	l := layoutFor(m.size)
	switch p {
	case PaneFolders:
		return max(l.folders.size.Rows-titleRows, 1)
	case PaneList:
		return max(l.list.size.Rows-titleRows, 1)
	}
	return max(l.reader.size.Rows-headerRows, 1)
}

func (m Model) maxScroll() int {
	lines := wrap(m.open.body, layoutFor(m.size).reader.size.Columns-2*margin)
	return max(len(lines)-m.height(PaneReader), 0)
}

// fit keeps the selections and the scroll position valid for the size.
func (m Model) fit() Model {
	m.folder = m.folder.at(m.folder.selected, len(m.folders), m.height(PaneFolders))
	m.message = m.message.at(m.message.selected, len(m.rows), m.height(PaneList))
	m.open.scroll = min(m.open.scroll, m.maxScroll())
	return m
}

func (m Model) key(k term.Key) (Model, []Cmd) {
	m.error = ""
	if m.help {
		if k.Code == term.KeyEscape || k.Rune == 'q' || k.Rune == '?' {
			m.help = false
		}
		return m, nil
	}
	if k.Mods == term.ModCtrl {
		switch k.Rune {
		case 'd':
			return m.move(max(m.height(m.focus)/2, 1))
		case 'u':
			return m.move(-max(m.height(m.focus)/2, 1))
		}
	}
	if k.Mods&(term.ModCtrl|term.ModAlt|term.ModSuper) != 0 {
		return m, nil
	}

	// The panes that can be focused: the reader only with a message in it.
	last := PaneList
	if m.open.row.ID != "" {
		last = PaneReader
	}
	switch {
	case k.Code == term.KeyDown || k.Rune == 'j':
		return m.move(1)
	case k.Code == term.KeyUp || k.Rune == 'k':
		return m.move(-1)
	case k.Code == term.KeyHome || k.Rune == 'g':
		return m.move(-farthest)
	case k.Code == term.KeyEnd || k.Rune == 'G':
		return m.move(farthest)
	case k.Code == term.KeyTab && k.Mods == term.ModShift:
		m.focus = (m.focus + last) % (last + 1)
	case k.Code == term.KeyTab:
		m.focus = (m.focus + 1) % (last + 1)
	case k.Code == term.KeyRight || k.Rune == 'l':
		m.focus = min(m.focus+1, last)
	case k.Code == term.KeyLeft || k.Rune == 'h' || k.Code == term.KeyEscape || k.Rune == 'q':
		m.focus = max(m.focus-1, PaneFolders)
	case k.Code == term.KeyEnter && m.focus == PaneFolders:
		m.focus = PaneList
	case k.Code == term.KeyEnter && m.focus == PaneList:
		return m.openSelected()
	case k.Rune == '?':
		m.help = true
	}
	return m, nil
}

// move moves the focused pane's selection, or scrolls the reader.
func (m Model) move(delta int) (Model, []Cmd) {
	switch m.focus {
	case PaneFolders:
		return m.selectFolder(m.folder.selected + delta)
	case PaneList:
		m.message = m.message.at(m.message.selected+delta, len(m.rows), m.height(PaneList))
	case PaneReader:
		m.open.scroll = max(min(m.open.scroll+delta, m.maxScroll()), 0)
	}
	return m, nil
}

func (m Model) selectFolder(i int) (Model, []Cmd) {
	before := m.current()
	m.folder = m.folder.at(i, len(m.folders), m.height(PaneFolders))
	if m.current() == before {
		return m, nil
	}
	return m.load()
}

// load empties the list and the reader and asks for the current folder.
func (m Model) load() (Model, []Cmd) {
	m.rows, m.message, m.loading, m.open = nil, cursor{}, true, reader{}
	return m, []Cmd{LoadFolder{ID: m.current()}}
}

func (m Model) openSelected() (Model, []Cmd) {
	i := m.message.selected
	if i >= len(m.rows) {
		return m, nil
	}
	m.focus = PaneReader
	if m.rows[i].ID == m.open.row.ID {
		return m, nil
	}
	if m.rows[i].Unread {
		m.rows = slices.Clone(m.rows)
		m.rows[i].Unread = false
		m.folders = slices.Clone(m.folders)
		folder := &m.folders[m.folder.selected]
		folder.Unread = max(folder.Unread-1, 0)
	}
	m.open = reader{row: m.rows[i], loading: true}
	return m, []Cmd{OpenMessage{Folder: m.current(), ID: m.rows[i].ID}}
}

// hit finds the pane at x, y and the row within the pane.
func (m Model) hit(x, y int) (pane Pane, row int, ok bool) {
	l := layoutFor(m.size)
	if l.narrow {
		return m.focus, y, l.list.contains(x, y)
	}
	for p, r := range []rect{l.folders, l.list, l.reader} {
		if r.contains(x, y) {
			return Pane(p), y - r.y, true
		}
	}
	return 0, 0, false
}

// click selects and focuses what was clicked. A click on the focused selection
// opens it. On a narrow screen, a click on the title goes back.
func (m Model) click(ev term.Mouse) (Model, []Cmd) {
	if ev.Kind != term.MousePress || ev.Button != term.ButtonLeft {
		return m, nil
	}
	if m.help {
		m.help = false
		return m, nil
	}
	pane, row, ok := m.hit(ev.X, ev.Y)
	if !ok {
		return m, nil
	}
	if row < titleRows && layoutFor(m.size).narrow {
		m.focus = max(m.focus-1, PaneFolders)
		return m, nil
	}
	focused := m.focus == pane
	switch pane {
	case PaneFolders:
		m.focus = pane
		i := m.folder.top + row - titleRows
		switch {
		case row < titleRows || i >= len(m.folders):
		case focused && i == m.folder.selected:
			m.focus = PaneList
		default:
			return m.selectFolder(i)
		}
	case PaneList:
		m.focus = pane
		i := m.message.top + row - titleRows
		switch {
		case row < titleRows || i >= len(m.rows):
		case focused && i == m.message.selected:
			return m.openSelected()
		default:
			m.message = m.message.at(i, len(m.rows), m.height(PaneList))
		}
	case PaneReader:
		if m.open.row.ID != "" {
			m.focus = pane
		}
	}
	return m, nil
}

// wheel scrolls the pane under the pointer and leaves focus and selection.
func (m Model) wheel(ev term.Wheel) Model {
	pane, _, ok := m.hit(ev.X, ev.Y)
	if !ok || m.help {
		return m
	}
	delta := ev.DY * wheelLines
	switch pane {
	case PaneFolders:
		m.folder = m.folder.scroll(delta, len(m.folders), m.height(pane))
	case PaneList:
		m.message = m.message.scroll(delta, len(m.rows), m.height(pane))
	case PaneReader:
		m.open.scroll = max(min(m.open.scroll+delta, m.maxScroll()), 0)
	}
	return m
}

func (m Model) foldersLoaded(folders []Folder) (Model, []Cmd) {
	before := m.current()
	m.folders = folders
	i := slices.IndexFunc(folders, func(f Folder) bool { return f.ID == before })
	m.folder = m.folder.at(max(i, 0), len(folders), m.height(PaneFolders))
	switch {
	case len(folders) == 0:
		m.rows, m.message, m.loading, m.open = nil, cursor{}, false, reader{}
		m.focus = min(m.focus, PaneList)
	case i < 0:
		m.focus = min(m.focus, PaneList)
		return m.load()
	}
	return m, nil
}

func (m Model) folderLoaded(msg FolderLoaded) Model {
	if msg.ID != m.current() {
		return m
	}
	// New mail must not move the selection to another message.
	i := m.message.selected
	if i < len(m.rows) {
		selected := m.rows[i].ID
		if j := slices.IndexFunc(msg.Rows, func(r Row) bool { return r.ID == selected }); j >= 0 {
			i = j
		}
	}
	m.rows, m.loading = msg.Rows, false
	m.message = m.message.at(i, len(m.rows), m.height(PaneList))
	return m
}

func (m Model) failed(msg Failed) Model {
	m.error = msg.Text
	switch cmd := msg.Cmd.(type) {
	case LoadFolders:
		m.loading = false
	case LoadFolder:
		if cmd.ID == m.current() {
			m.loading = false
		}
	case OpenMessage:
		if cmd.Folder == m.current() && cmd.ID == m.open.row.ID {
			m.open = reader{}
			m.focus = min(m.focus, PaneList)
		}
	}
	return m
}

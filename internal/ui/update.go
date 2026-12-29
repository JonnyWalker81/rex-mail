package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"rex-mail/internal/term"
)

const (
	wheelLines = 3
	// pageSize is how many messages of a folder are asked for at a time, and
	// the next page is asked for moreWithin messages before the end.
	pageSize   = 50
	moreWithin = 10
	// farthest moves to the end of anything.
	farthest = 1 << 30
)

// Update returns the screen after msg, and what to fetch for it. It does not
// change m.
func Update(m Model, msg Msg) (Model, []Cmd) {
	// New mail must not move the selection to another message.
	before := m.shown().rows
	next, cmds := m.update(msg)
	next = next.see()
	// A place that was just arrived at has its own selection.
	if m.going == nil || next.going != nil {
		next = next.reselect(before)
	}
	next, more := next.more()
	next, glance := next.watchSelection()
	next, lay := next.layOut()
	next, raster := next.rasterize()
	next, images := next.fetchImages()
	next, step := next.animate()
	next, watch := next.follow()
	next, look := next.watchDraft()
	// A label must not be left on what is no longer under it.
	next = next.dropStaleHints()
	return next, slices.Concat(cmds, more, glance, lay, raster, images, step, watch, look)
}

func (m Model) update(msg Msg) (Model, []Cmd) {
	switch msg := msg.(type) {
	case Resized:
		if box, ok := m.overlay.(reviewBox); ok && msg.Size.Columns != m.size.Columns {
			box.top, box.seen = 0, 0 // the lines are others
			m.overlay = box
		}
		if m.size == (term.Size{}) {
			m.message.top = 0 // nothing was on screen yet to be scrolled
		}
		m.size = msg.Size
		if msg.Cell.Width > 0 && msg.Cell.Height > 0 {
			m.cell = msg.Cell
		}
		return m.fit(), nil
	case Input:
		switch ev := msg.Event.(type) {
		case tea.KeyPressMsg:
			return m.key(ev)
		case tea.MouseClickMsg:
			return m.click(ev.Mouse())
		case tea.MouseWheelMsg:
			return m.wheel(ev.Mouse()), nil
		case tea.PasteMsg:
			return m.paste(ev.Content), nil
		case uv.KittyGraphicsEvent:
			if string(ev.Payload) != "OK" {
				m.note = "The terminal could not show an image."
			}
		}
	case Inboxes:
		m.inboxes, m.pausedUntil = msg.Accounts, msg.PausedUntil
	case FoldersLoaded:
		if msg.Request.Switch != m.switches {
			break
		}
		m.accounts = msg.Accounts
		if m.going != nil && len(m.folders) == 0 {
			return m.arrive(msg)
		}
		// Those on screen have better counts.
		if msg.Uncounted && slices.ContainsFunc(msg.Folders, func(f Folder) bool { return f.ID == m.current() }) {
			return m, nil
		}
		return m.foldersLoaded(msg.Folders)
	case Go:
		return m.goTo(msg)
	case PopOutCurrent:
		return m.popOut(msg.Float)
	case HandoffCurrent:
		return m.handoff()
	case QuickReply:
		m, cmds := m.compose(ComposeReply)
		for i, cmd := range cmds {
			if c, ok := cmd.(Compose); ok {
				c.Text = msg.Text
				cmds[i] = c
			}
		}
		return m, cmds
	case HandedOff:
		return m, []Cmd{OpenHandoff{Command: msg.Command, Document: msg.Document}}
	case Noted:
		m.note = msg.Text
	case Outbox:
		return m.outboxChanged(msg.Items), nil
	case ShowDraft:
		return m.showDraft(msg.ID, msg.Note), nil
	case lookAgain:
		return m.lookAtDraft(msg)
	case DraftMade:
		return m, []Cmd{DraftDo{ID: msg.ID, Act: DraftEdit}}
	case FolderLoaded:
		return m.folderLoaded(msg)
	case Waiting:
		m.waiting = msg.For
	case Settled:
		return m.settled(msg)
	case busyStep:
		return m.stepped(msg), nil
	case MessageLoaded:
		m = m.remember(msg)
		if m.going != nil && msg.Folder == m.current() && msg.Row.at() == m.going.Place.at() {
			return m.landed(msg.Row)
		}
		if msg.Folder == m.current() && msg.ID == m.open.row.ID {
			m.open.mail, m.open.raw, m.open.state = &msg.Mail, msg.Raw, nil
		}
	case LaidOut:
		req := msg.Request
		shape := textShape{req.Width, req.Cell, req.Remote != nil}
		if req.Folder == m.current() && req.ID == m.open.row.ID && shape == m.open.asked {
			old := m.open.page.links
			m.open.page = compose(req.Mail, msg.Doc, m.open.row.Date, req.Width, m.only != nil)
			m.open.link[modeText] = found(m.open.link[modeText], old, m.open.page.links, func(l link) string { return l.url })
			m.open.source = msg.Source
			for i := range m.open.page.images {
				m.lastImage++
				m.open.page.images[i].Image.ID = m.lastImage
			}
		}
	case Rasterized:
		return m.rasterized(msg), nil
	case ImagesFetched:
		return m.imagesFetched(msg), nil
	case Opened:
		if msg.Err != nil {
			m.note = "Could not open the link: " + msg.Err.Error()
		} else {
			m.note = "Opened " + msg.URL
		}
	case Watching:
		if msg.Folder == m.watch.folder {
			m.watch.state = msg.State
			// Each new attempt gives its reason again.
			if msg.Why != "" && msg.Why != m.watch.why {
				m.note, m.watch.why = msg.Why, msg.Why
			}
		}
	case MailChanged:
		if msg.Folder == m.current() {
			return m.refresh()
		}
	case FlagsSeen:
		if msg.Folder == m.current() {
			return m.flagsSeen(msg)
		}
	case Changed:
		m = m.settle(msg.Cmd, true)
		if mv, ok := msg.Cmd.(Move); ok && m.only != nil && mv.ID == m.open.row.ID {
			return m.movedAlone()
		}
		return m, nil
	case Failed:
		return m.failed(msg)
	case SetupNeeded:
		if msg.Request.Switch != m.switches {
			break
		}
		// Nothing that is on screen is known to be of this setup.
		clean := m.cleared()
		clean.setup, clean.accounts = &msg, msg.Accounts
		return clean, nil
	}
	return m, nil
}

// reselect keeps the selection on the message it was on when the list was
// before. If that has gone, the one that took its place is placed there.
func (m Model) reselect(before []Row) Model {
	rows := m.shown().rows
	// Otherwise a list that the wheel has scrolled would jump back.
	if slices.Equal(before, rows) {
		return m
	}
	i := m.message.selected
	var id MessageID
	if i < len(before) {
		id = before[i].ID
	}
	// What is being read may have been opened before it was listed.
	if j := indexRow(rows, m.open.row.ID); m.focus == PaneReader && j >= 0 && indexRow(before, m.open.row.ID) < 0 {
		i = j
	} else if j := indexRow(rows, id); j >= 0 {
		// A list scrolled from its start goes on showing the same rows.
		if m.message.top > 0 {
			m.message.top += j - i
		}
		i = j
	}
	m.message = m.message.at(i, len(rows), m.height(PaneList))
	return m
}

func indexRow(rows []Row, id MessageID) int {
	return slices.IndexFunc(rows, func(r Row) bool { return r.ID == id })
}

// more asks for the next page when the selection or the end of what is on
// screen comes near the last message that is listed.
func (m Model) more() (Model, []Cmd) {
	reached := max(m.message.selected, m.message.top+m.height(PaneList)-1)
	c := m.shown()
	if m.only != nil || m.listState != nil || len(c.rows) >= c.total || reached < len(c.rows)-moreWithin {
		return m, nil
	}
	m.listState = loading{}
	// The server makes the pending changes before it answers this.
	m, load := m.list(len(c.rows), pageSize)
	return m, []Cmd{load}
}

// layOut asks for the text of the open message when it has not been asked for in
// the reader's shape.
func (m Model) layOut() (Model, []Cmd) {
	remote, ok := m.open.remote.(fetched)
	shape := textShape{max(m.layout(m.size).reader.size.Columns-2*margin, 1), m.cell, ok}
	if m.open.mail == nil || m.open.asked == shape {
		return m, nil
	}
	m.open.asked = shape
	return m, []Cmd{LayOut{Folder: m.current(), ID: m.open.row.ID, Mail: *m.open.mail, Raw: m.open.raw,
		Width: shape.width, Cell: shape.cell, Remote: remote.images}}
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
	l := m.layout(m.size)
	switch p {
	case PaneFolders:
		rows := l.folders.size.Rows - titleRows
		if len(m.outbox) > 0 {
			rows-- // the Outbox row
		}
		return max(rows, 1)
	case PaneList:
		return max(l.list.size.Rows-titleRows, 1)
	}
	return max(l.reader.size.Rows-m.readerTop(), 1)
}

// fit keeps the selections and the scroll position valid for the size.
func (m Model) fit() Model {
	m.folder = m.folder.at(m.folder.selected, len(m.folders), m.height(PaneFolders))
	m.message = m.message.at(m.message.selected, len(m.shown().rows), m.height(PaneList))
	return m
}

func (m Model) key(k tea.KeyPressMsg) (Model, []Cmd) {
	if m.isStray(k) {
		m.stray--
		return m, nil
	}
	m.stray = 0
	// The warning of a link must have been on screen before the link opens, so
	// a notice over it goes first.
	covered := m.note != "" && m.warns()
	// A notice stays until the next key, and so does why there is no picture.
	m.note = ""
	if covered && (k.Code == tea.KeyEnter || k.Text == "o") {
		return m, nil
	}
	m = m.takeOver()
	if _, failed := m.open.picture.(unrendered); failed {
		m.open.picture = nil
	}
	switch box := m.overlay.(type) {
	case helpOverlay:
		if k.Code == tea.KeyEscape || is(k, 'q') || is(k, '?') {
			m.overlay = nil
		}
		return m, nil
	case picker:
		return m.pick(box, k)
	case accountPicker:
		return m.pickAccount(box, k)
	case searchBox:
		return m.typeQuery(box, k)
	case reviewBox:
		return m.reviewKey(box, k)
	case outboxBox:
		return m.outboxKey(box, k)
	case hints:
		return m.typeLabel(box, k)
	}
	if m.only != nil {
		return m.keyAlone(k)
	}
	if delta, ok := scrollKey(k, m.height(m.focus)); ok {
		return m.move(delta)
	}
	if k.Mod == tea.ModCtrl && k.Code == 'r' {
		return m.reload()
	}
	if k.Mod&chord != 0 {
		return m, nil
	}

	// The panes that can be focused: the reader only with a message in it, or
	// one to preview.
	last := PaneList
	if _, ok := m.selected(); m.open.row.ID != "" || ok && m.previews() {
		last = PaneReader
	}
	was := m.focus
	// How a message is shown can be chosen in the reader, and from the list
	// while the reader previews the selection.
	row, ok := m.selected()
	previewing := m.focus == PaneList && m.previews() && ok && (row.ID == m.open.row.ID || k.Text == "v")
	if (previewing || m.focus == PaneReader) && len(k.Text) == 1 && strings.Contains("vSi", k.Text) {
		return m.present(rune(k.Text[0]))
	}
	switch {
	case k.Code == tea.KeyDown || k.Text == "j":
		return m.move(1)
	case k.Code == tea.KeyUp || k.Text == "k":
		return m.move(-1)
	case k.Code == tea.KeyHome || k.Text == "g":
		return m.move(-farthest)
	case k.Code == tea.KeyEnd || k.Text == "G":
		return m.move(farthest)
	case m.focus == PaneReader && k.Code == tea.KeyTab && len(m.links()) > 0:
		step := 1
		if k.Mod == tea.ModShift {
			step = -1
		}
		return m.stepLink(step), nil
	case m.focus == PaneReader && (k.Code == tea.KeyEnter || k.Text == "o"):
		return m.openFocused()
	case m.focus == PaneReader && k.Text == "y":
		return m.copyFocused()
	case m.focus == PaneReader && k.Text == "f":
		return m.showHints(false)
	case m.focus != PaneReader && k.Text == "/" && m.current() != "":
		return m.startSearch(), nil
	case m.focus == PaneList && m.source != nil && (k.Code == tea.KeyEscape || k.Text == "q"):
		return m.show(nil)
	case k.Code == tea.KeyTab && k.Mod == tea.ModShift:
		m.focus = (m.focus + last) % (last + 1)
	case k.Code == tea.KeyTab:
		m.focus = (m.focus + 1) % (last + 1)
	case k.Code == tea.KeyRight || k.Text == "l":
		m.focus = min(m.focus+1, last)
	case k.Code == tea.KeyLeft || k.Text == "h" || k.Code == tea.KeyEscape || k.Text == "q":
		m.focus = max(m.focus-1, PaneFolders)
	case k.Code == tea.KeyEnter && m.focus == PaneFolders:
		m.focus = PaneList
	case k.Code == tea.KeyEnter && m.focus == PaneList:
		return m.openSelected()
	case k.Text == "a" || k.Text == "[" || k.Text == "]":
		return m.changeAccount(rune(k.Text[0]))
	case k.Text == "r":
		// With no message to answer, r is for loading again.
		if _, _, ok := m.currentRow(); ok && m.focus != PaneFolders {
			return m.compose(ComposeReply)
		}
		return m.reload()
	case k.Text == "R":
		return m.compose(ComposeReplyAll)
	case k.Text == "F":
		return m.compose(ComposeForward)
	case k.Text == "c":
		return m.compose(ComposeNew)
	case k.Text == "O":
		return m.openOutbox(), nil
	case k.Text == "z":
		return m.undoSend()
	case len(k.Text) == 1 && strings.Contains("usedm#", k.Text):
		return m.triage(rune(k.Text[0]))
	case k.Text == "t" || k.Text == "f":
		return m.popOut(k.Text == "f")
	case k.Text == "A":
		return m.handoff()
	case k.Text == "?":
		m.overlay = helpOverlay{}
	}
	// Going into the reader takes the selected message along.
	if was != PaneReader && m.focus == PaneReader && m.previews() {
		m, peek := m.peek()
		m, read := m.markRead()
		return m, append(peek, read...)
	}
	return m, nil
}

// present changes how the message in the reader is shown. From the list, that
// is asking to see the selected message.
func (m Model) present(key rune) (Model, []Cmd) {
	var peek, read []Cmd
	if m.focus == PaneList {
		m, peek = m.peek() // the selection may not have rested yet
	}
	switch key {
	case 'v':
		m = m.showPicture()
	case 'S':
		m = m.showSource()
	default:
		if m.waits() {
			m.open.webPicture, m.open.webText = true, true
		}
	}
	// Last, for what waits for a key may load once it is chosen.
	if m.focus == PaneList {
		m, read = m.markRead()
	} else {
		m.open.chosen = true
	}
	return m, append(peek, read...)
}

// chord is the modifiers with which a key does not type. The Command key
// comes as Super with a letter and as Meta with an arrow.
const chord = tea.ModCtrl | tea.ModAlt | tea.ModSuper | tea.ModMeta | tea.ModHyper

// is says whether k is the character r, typed or held with a modifier.
func is(k tea.KeyPressMsg, r rune) bool {
	return k.Text == string(r) || k.Code == r && k.Mod&chord != 0
}

// scrollKey is how far k moves in something of which rows are on screen, if k
// is one of vim's scroll keys.
func scrollKey(k tea.KeyPressMsg, rows int) (delta int, ok bool) {
	if k.Mod != tea.ModCtrl {
		return 0, false
	}
	switch k.Code {
	case 'f':
		return rows, true
	case 'b':
		return -rows, true
	case 'd':
		return max(rows/2, 1), true
	case 'u':
		return -max(rows/2, 1), true
	}
	return 0, false
}

// move moves the focused pane's selection, or scrolls the reader.
func (m Model) move(delta int) (Model, []Cmd) {
	switch m.focus {
	case PaneFolders:
		return m.selectFolder(m.folder.selected + delta)
	case PaneList:
		m.message = m.message.at(m.message.selected+delta, len(m.shown().rows), m.height(PaneList))
		return m.markRead()
	case PaneReader:
		return m.scrollReader(delta), nil
	}
	return m, nil
}

func (m Model) selectFolder(i int) (Model, []Cmd) {
	before := m.current()
	m.folder = m.folder.at(i, len(m.folders), m.height(PaneFolders))
	if m.current() == before {
		return m, nil
	}
	m.source = nil
	return m.load()
}

// load empties the list and the reader and asks for what the list is to hold.
func (m Model) load() (Model, []Cmd) {
	m.rows, m.total, m.message, m.open, m.keptUnread, m.chosen = nil, 0, cursor{}, reader{}, "", ""
	if _, picking := m.overlay.(picker); picking {
		m.overlay = nil // its message is no longer listed
	}
	m.gen++
	m.listState = loading{}
	m, load := m.list(0, pageSize)
	return m, []Cmd{load}
}

// reload asks for the folders and the listed messages again, and leaves them
// on screen until the answer comes. The watch starts afresh.
func (m Model) reload() (Model, []Cmd) {
	// The config file may now name another account.
	m.setup, m.foldersState, m.watch, m.recent = nil, loading{}, watch{}, nil
	cmds := []Cmd{m.loadFolders()}
	if m.current() != "" {
		m.gen++
		m.listState = loading{}
		var load LoadFolder
		m, load = m.list(0, max(len(m.shown().rows), pageSize))
		cmds = append(cmds, load)
	}
	if _, broken := m.open.state.(failed); broken {
		m.open.state = loading{}
		cmds = append(cmds, OpenMessage{Folder: m.current(), ID: m.open.row.ID})
	}
	return m, cmds
}

func (m Model) openSelected() (Model, []Cmd) {
	if _, ok := m.selected(); !ok {
		return m, nil
	}
	m.focus = PaneReader
	m, cmds := m.peek()
	// Opening is asking to read it, even after u.
	m.keptUnread = ""
	m, read := m.markRead()
	return m, append(cmds, read...)
}

// markRead marks the selected message chosen, and read. Only what the user does
// calls it, so that a message the screen selected by itself stays unread.
func (m Model) markRead() (Model, []Cmd) {
	row, ok := m.selected()
	m.chosen = row.ID
	if ok && row.ID == m.open.row.ID {
		m.open.chosen = true
	}
	if !ok || !row.Unread || row.ID == m.keptUnread {
		return m, nil
	}
	return m.ask(SetFlag{Folder: m.current(), ID: row.ID, Flag: FlagRead, On: true})
}

// takeOver leaves a place on the way, now that the user is moving about. With
// nothing listed there is nowhere to move, and ctrl+r is to try again.
func (m Model) takeOver() Model {
	if len(m.folders) > 0 && m.only == nil {
		m.going = nil
	}
	return m
}

// hit finds the pane at x, y and the row within the pane.
func (m Model) hit(x, y int) (pane Pane, row int, ok bool) {
	l := m.layout(m.size)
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

// click selects and focuses what was clicked. A click on the focused selection,
// or on a link, opens it. On a narrow screen, a click on the title goes back.
func (m Model) click(ev tea.Mouse) (Model, []Cmd) {
	if ev.Button != tea.MouseLeft {
		return m, nil
	}
	m = m.takeOver()
	m.stray = 0
	if _, reviewing := m.overlay.(reviewBox); reviewing {
		return m.leaveReview(), nil
	}
	if m.overlay != nil {
		m.overlay = nil
		return m, nil
	}
	pane, row, ok := m.hit(ev.X, ev.Y)
	if !ok {
		return m, nil
	}
	if m.only != nil {
		return m.clickLink(ev.X, row)
	}
	if row < titleRows && m.layout(m.size).narrow {
		m.focus = max(m.focus-1, PaneFolders)
		return m, nil
	}
	focused := m.focus == pane
	switch pane {
	case PaneFolders:
		if len(m.outbox) > 0 && row == layoutFor(m.size).folders.size.Rows-1 {
			return m.openOutbox(), nil
		}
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
		case row < titleRows || i >= len(m.shown().rows):
		case focused && i == m.message.selected:
			return m.openSelected()
		default:
			m.message = m.message.at(i, len(m.shown().rows), m.height(PaneList))
			return m.markRead()
		}
	case PaneReader:
		if m.open.row.ID == "" {
			break
		}
		m.focus, m.open.chosen = pane, true
		var read []Cmd
		if selected, ok := m.selected(); ok && selected.ID == m.open.row.ID {
			m, read = m.markRead()
		}
		m, open := m.clickLink(ev.X, row)
		return m, append(read, open...)
	}
	return m, nil
}

// clickLink opens the link at column x of a row of the reader, if there is one.
func (m Model) clickLink(x, row int) (Model, []Cmd) {
	row -= m.readerTop()
	column := x - m.layout(m.size).reader.x - m.indent()
	if at := m.linkAt(m.top()+row, column); at > 0 && row >= 0 {
		return m.followLink(at, true)
	}
	return m, nil
}

// wheel scrolls the pane under the pointer and leaves focus and selection.
func (m Model) wheel(ev tea.Mouse) Model {
	dy := 0
	switch ev.Button {
	case tea.MouseWheelUp:
		dy = -1
	case tea.MouseWheelDown:
		dy = 1
	}
	pane, _, ok := m.hit(ev.X, ev.Y)
	if box, reviewing := m.overlay.(reviewBox); reviewing && pane == PaneReader {
		return m.scrollReview(box, dy*wheelLines)
	}
	if !ok || m.overlay != nil {
		return m
	}
	delta := dy * wheelLines
	switch pane {
	case PaneFolders:
		m.folder = m.folder.scroll(delta, len(m.folders), m.height(pane))
	case PaneList:
		m.message = m.message.scroll(delta, len(m.shown().rows), m.height(pane))
	case PaneReader:
		return m.scrollReader(delta)
	}
	return m
}

func (m Model) foldersLoaded(folders []Folder) (Model, []Cmd) {
	before := m.current()
	m.folders, m.foldersState = folders, nil
	i := slices.IndexFunc(folders, func(f Folder) bool { return f.ID == before })
	m.folder = m.folder.at(max(i, 0), len(folders), m.height(PaneFolders))
	switch {
	case m.only != nil && i < 0 && len(folders) > 0:
		return m.lose(), nil
	case len(folders) == 0:
		m.source, m.rows, m.total, m.message, m.listState, m.open = nil, nil, 0, cursor{}, nil, reader{}
		m.listing, m.missed = false, false
		m.focus = min(m.focus, PaneList)
	case i < 0:
		m.source, m.focus = nil, min(m.focus, PaneList)
		return m.load()
	}
	return m, nil
}

func (m Model) folderLoaded(msg FolderLoaded) (Model, []Cmd) {
	if msg.Request.ID != m.current() || msg.Request.Gen != m.gen {
		return m, nil
	}
	switch {
	case !msg.Known:
		m = m.listed(msg)
	case len(m.rows) == 0: // otherwise what is on screen is at least as new
		m.rows, m.total = msg.Rows, msg.Total
	}
	var cmds, again []Cmd
	if m.going != nil {
		m, cmds = m.seek(msg.Known)
	}
	if m.only != nil && !msg.Known && m.expunged() {
		return m.lose(), cmds
	}
	if !m.listing && m.missed {
		m, again = m.refresh()
	}
	return m, append(cmds, again...)
}

// listed takes in a page of the current folder.
func (m Model) listed(msg FolderLoaded) Model {
	m.listState, m.listing, m.total = nil, false, msg.Total
	if msg.Request.Offset == 0 {
		m.rows = msg.Rows
		return m
	}
	// Mail that arrived since the page before shifts the pages, so that this
	// one repeats rows.
	rows := slices.Clip(m.rows)
	for _, row := range msg.Rows {
		if indexRow(m.rows, row.ID) < 0 {
			rows = append(rows, row)
		}
	}
	if len(rows) == len(m.rows) {
		m.total = len(rows) // there is no more to ask for
	}
	m.rows = rows
	return m
}

func (m Model) failed(msg Failed) (Model, []Cmd) {
	if m.only != nil {
		if next, cmds, done := m.failedAlone(msg); done {
			return next, cmds
		}
	}
	var folder FolderID // the one that the command is about
	switch cmd := msg.Cmd.(type) {
	case LoadFolders:
		if cmd.Switch != m.switches {
			return m, nil
		}
		m.accounts = msg.Accounts
		if msg.Stale { // nothing on screen is of the account now set up
			m, _ = m.foldersLoaded(nil)
			m.overlay, m.recent = nil, nil
			m.gen++
		}
		m.foldersState = failed{msg.Text}
		if len(m.folders) > 0 {
			m.note = msg.Text
		}
	case LoadFolder:
		if cmd.ID == m.current() && cmd.Gen == m.gen {
			m.listState, m.listing, m.missed = failed{msg.Text}, false, false
			if len(m.rows) > 0 {
				m.note = msg.Text
			}
		}
	case OpenMessage:
		folder = cmd.Folder
		if cmd.Folder == m.current() && cmd.ID == m.open.row.ID {
			m.open.state = failed{msg.Text}
		}
	case Handoff:
		folder = cmd.Folder
		m.note = "Could not hand it off. " + msg.Text
	case Compose:
		folder = cmd.Folder
		m.note = "Could not start the draft. " + msg.Text
	case OpenPlace:
		if m.going != nil && m.going.Chosen {
			m.note = msg.Text
		}
	case SetFlag:
		folder = cmd.Folder
		m = m.settle(cmd, false)
		m.note = "Could not change the message. " + msg.Text
	case Move:
		folder = cmd.Folder
		m = m.settle(cmd, false)
		m.note = "Could not move the message. " + msg.Text
	}
	// With nothing listed, as after an account fails to sign in, there is no
	// folder to list again.
	if msg.Stale && folder != "" && folder == m.current() {
		m.note, m.focus = msg.Text, PaneList
		m, cmds := m.load()
		return m, append([]Cmd{m.loadFolders()}, cmds...)
	}
	return m, nil
}

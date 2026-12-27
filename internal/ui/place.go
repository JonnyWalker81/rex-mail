package ui

import (
	"slices"

	"rex-mail/internal/mail"
)

// Showing is how a block has its selected message on screen.
type Showing string

const (
	ViewList    Showing = "list"
	ViewReader  Showing = "reader"
	ViewPicture Showing = "picture"
	ViewSource  Showing = "source"
)

var viewsOfModes = [viewModes]Showing{modeText: ViewReader, modePicture: ViewPicture, modeSource: ViewSource}

// Place is where a block is, in terms that outlast it: folders and messages go
// by what the server calls them, not by the IDs of one run.
type Place struct {
	Account string `json:"account"`
	Folder  string `json:"folder"`
	// UIDValidity and UID name the message, and are zero without one.
	UIDValidity uint32  `json:"uidvalidity,omitempty"`
	UID         uint32  `json:"uid,omitempty"`
	View        Showing `json:"view,omitempty"`
	Query       string  `json:"query,omitempty"` // of the search listed
}

// Go asks for the block to show a place. What of it no longer exists is left
// out: without the message, its folder is shown, and without the account, the
// first one.
type Go struct {
	Place Place
	// Chosen says that the user picked the message, which marks it read. A
	// place that is only restored marks nothing.
	Chosen bool
}

func (Go) msg() {}

const (
	// A message further down a folder than reach messages is not looked for.
	reach     = 2000
	reachPage = 200
)

// Place is where the block is, and whether that is settled enough to keep.
func (m Model) Place() (Place, bool) {
	if m.going != nil || m.setup != nil || m.current() == "" || m.accounts.Current == "" ||
		len(m.rows) == 0 && m.listState != nil {
		return Place{}, false
	}
	p := Place{Account: m.accounts.Current, Folder: m.folders[m.folder.selected].Key, View: ViewList}
	if search, ok := m.source.(Search); ok {
		p.Query = search.Line
	}
	row, inReader, ok := m.currentRow()
	if inReader {
		p.View = ViewReader
	}
	if ok {
		p.UIDValidity, p.UID = row.UIDValidity, row.UID
		if m.mode != modeText {
			p.View = viewsOfModes[m.mode]
		}
	}
	return p, true
}

// currentRow is the message that the user is on: the open one when the reader
// has the keys, and else the one selected in the list.
func (m Model) currentRow() (row Row, inReader, ok bool) {
	if m.focus == PaneReader && m.open.row.ID != "" {
		return m.open.row, true, true
	}
	row, ok = m.selected()
	return row, false, ok
}

// PopOut asks for another block on a message, and for Noted if it cannot be
// made.
type PopOut struct {
	Place Place
	Float bool // in a floating layer, and else in a tab
}

func (PopOut) cmd() {}

// PopOutCurrent is the message that the user is on, in a block of its own.
type PopOutCurrent struct{ Float bool }

func (PopOutCurrent) msg() {}

// Handoff asks for HandedOff: an opened message for the command that the user
// configured, or Noted when there is none.
type Handoff struct {
	Folder FolderID
	ID     MessageID
}

// OpenHandoff asks for a terminal beside the block that runs Command on a file
// holding Document, and for Noted if it cannot be made.
type OpenHandoff struct {
	Command  []string
	Document []byte
}

func (Handoff) cmd()     {}
func (OpenHandoff) cmd() {}

// HandoffCurrent hands off the message that the user is on.
type HandoffCurrent struct{}

// HandedOff is the answer to a Handoff.
type HandedOff struct {
	Command  []string
	Document []byte
}

func (HandoffCurrent) msg() {}
func (HandedOff) msg()      {}

func (m Model) handoff() (Model, []Cmd) {
	row, _, ok := m.currentRow()
	if !ok {
		m.note = "There is no message to hand off."
		return m, nil
	}
	return m, []Cmd{Handoff{Folder: m.current(), ID: row.ID}}
}

// Noted is something to tell the user until the next key.
type Noted struct{ Text string }

func (Noted) msg() {}

func (m Model) popOut(float bool) (Model, []Cmd) {
	place, settled := m.Place()
	if !settled || place.UID == 0 {
		m.note = "There is no message to open."
		return m, nil
	}
	place.View, place.Query = ViewReader, ""
	return m, []Cmd{PopOut{Place: place, Float: float}}
}

// goTo starts afresh on the account of a place, and goes on to the rest of it
// once the folders are there.
func (m Model) goTo(msg Go) (Model, []Cmd) {
	next := m.cleared()
	if msg.Place.Account != "" {
		next.account = msg.Place.Account
	}
	next.switches++
	next.accounts = Accounts{m.accounts.All, next.account}
	next.foldersState = loading{}
	next.gen++
	next.going = &msg
	return next, []Cmd{next.loadFolders()}
}

// arrive lists the folder of the place gone to, if the account and the folder
// are still there.
func (m Model) arrive(folders []Folder) (Model, []Cmd) {
	want := m.going.Place
	i := slices.IndexFunc(folders, func(f Folder) bool { return f.Key == want.Folder })
	if m.accounts.Current != want.Account || i < 0 {
		if m.accounts.Current != want.Account {
			m.account = "" // the block's own from here on
		}
		m.going = nil
		return m.foldersLoaded(folders)
	}
	m.folders, m.foldersState = folders, nil
	m.folder = m.folder.at(i, len(folders), m.height(PaneFolders))
	if want.Query != "" {
		if query, err := mail.ParseQuery(want.Query); err == nil {
			m.source = Search{Line: want.Query, Query: query}
		}
	}
	return m.load()
}

// seek selects the message of the place gone to, asking for more of the folder
// until it is listed or cannot be any further down.
func (m Model) seek() (Model, []Cmd) {
	want := *m.going
	i := slices.IndexFunc(m.rows, func(r Row) bool { return r.UIDValidity == want.Place.UIDValidity && r.UID == want.Place.UID })
	if i < 0 {
		n := len(m.rows)
		// A folder is listed with the latest UID first.
		if want.Place.UID != 0 && n > 0 && n < min(m.total, reach) &&
			m.rows[n-1].UIDValidity == want.Place.UIDValidity && m.rows[n-1].UID > want.Place.UID {
			m.listState = loading{}
			return m, []Cmd{LoadFolder{ID: m.current(), Source: m.source, Offset: n, Limit: reachPage, Gen: m.gen}}
		}
		m.going = nil
		return m, nil
	}
	m.going = nil
	m.message = m.message.at(i, len(m.rows), m.height(PaneList))
	m.mode = modeText
	switch want.Place.View {
	case ViewPicture:
		m.mode = modePicture
	case ViewSource:
		m.mode = modeSource
	}
	var peek, read []Cmd
	if want.Place.View != ViewList && want.Place.View != "" {
		m.focus = PaneReader
		m, peek = m.peek()
	}
	if want.Chosen {
		m, read = m.markRead()
	}
	return m, append(peek, read...)
}

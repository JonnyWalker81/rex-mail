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
	row, ok := m.selected()
	if m.focus == PaneReader && m.open.row.ID != "" {
		row, ok = m.open.row, true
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

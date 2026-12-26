package ui

import "slices"

// WatchState is whether what is listed follows the server.
type WatchState uint8

const (
	// WatchStarting is before the watch has said anything, and shows nothing.
	WatchStarting WatchState = iota
	WatchLive
	WatchReconnecting
	WatchOff
)

var watchStates = [...]string{WatchStarting: "", WatchLive: "live", WatchReconnecting: "reconnecting…", WatchOff: "off"}

// Watch asks for a folder to be watched, in place of the folder watched before.
// "" watches none. What happens comes back as Watching, MailChanged and
// FlagsSeen.
type Watch struct{ Folder FolderID }

func (Watch) cmd() {}

// Watching says how the watch of a folder stands.
type Watching struct {
	Folder FolderID
	State  WatchState
	Why    string // for WatchOff
}

// MailChanged says that messages of a folder may have come or gone.
type MailChanged struct{ Folder FolderID }

// FlagsSeen is a message's flags after they changed on the server.
type FlagsSeen struct {
	Folder          FolderID
	ID              MessageID
	Unread, Flagged bool
}

func (Watching) msg()    {}
func (MailChanged) msg() {}
func (FlagsSeen) msg()   {}

// watch is the folder that a Watch was asked for, and how it stands.
type watch struct {
	folder FolderID
	state  WatchState
}

// follow asks for the current folder to be the one watched.
func (m Model) follow() (Model, []Cmd) {
	if m.current() == m.watch.folder {
		return m, nil
	}
	m.watch = watch{folder: m.current()}
	return m, []Cmd{Watch{Folder: m.current()}}
}

// refresh asks for the folders and the listed messages again without saying so
// on screen. The open message stays as it is.
func (m Model) refresh() (Model, []Cmd) {
	m.gen++
	return m, []Cmd{m.loadFolders(), LoadFolder{ID: m.current(), Source: m.source, Limit: max(len(m.shown().rows), pageSize), Gen: m.gen}}
}

func (m Model) flagsSeen(msg FlagsSeen) (Model, []Cmd) {
	i := indexRow(m.rows, msg.ID)
	if i < 0 {
		return m, []Cmd{m.loadFolders()} // an unread count may have changed
	}
	row := m.rows[i]
	wasUnread := row.Unread
	row.Unread, row.Flagged = msg.Unread, msg.Flagged
	m.rows = slices.Clone(m.rows)
	m.rows[i] = row
	if wasUnread == msg.Unread {
		return m, nil
	}
	delta := -1
	if msg.Unread {
		delta = 1
	}
	m.folders = counted(m.folders, msg.Folder, delta)
	return m, []Cmd{m.loadFolders()}
}

// InboxUnread is how many messages of the inbox are unread, and whether there
// is an inbox to say it of.
func (m Model) InboxUnread() (int, bool) {
	folders := m.shown().folders
	i := slices.IndexFunc(folders, func(f Folder) bool { return f.Role == RoleInbox })
	if i < 0 {
		return 0, false
	}
	return folders[i].Unread, true
}

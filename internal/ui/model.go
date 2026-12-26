// Package ui is the mail screen as a pure function of what happened: Update
// takes input and data, and View draws the result. Anything that has to be
// fetched is asked for with a Cmd.
package ui

import "rex-mail/internal/term"

type (
	// FolderID names a mail folder.
	FolderID string
	// MessageID names a message within its folder.
	MessageID string
)

// Folder is one mail folder in the left column.
type Folder struct {
	ID     FolderID
	Name   string
	Unread int
}

// Row is one message in the list.
type Row struct {
	ID            MessageID
	From, Subject string
	Date          string // as shown
	Unread        bool
	Flagged       bool
	HasAttachment bool
}

// Line is one line of styled text.
type Line []term.Span

// Body is a message's text. Lines longer than the reader are wrapped.
type Body []Line

// Cmd asks the program around the UI to do something. Its outcome comes back
// as a Msg.
type Cmd interface{ cmd() }

// LoadFolders asks for FoldersLoaded, or SetupNeeded.
type LoadFolders struct{}

// LoadFolder asks for FolderLoaded: up to Limit messages of a folder, leaving
// out the Offset newest.
type LoadFolder struct {
	ID            FolderID
	Offset, Limit int
	// Gen counts the listings asked for. A request with a higher one replaces
	// all with a lower one.
	Gen int
}

// OpenMessage asks for MessageLoaded.
type OpenMessage struct {
	Folder FolderID
	ID     MessageID
}

func (LoadFolders) cmd() {}
func (LoadFolder) cmd()  {}
func (OpenMessage) cmd() {}

// Msg is something that happened.
type Msg interface{ msg() }

// Input is something that the user did.
type Input struct{ Event term.Event }

// Resized gives the screen's size.
type Resized struct{ Size term.Size }

// FoldersLoaded is every folder. It can arrive again to update the counts.
type FoldersLoaded struct{ Folders []Folder }

// FolderLoaded is the messages that Request asked for, newest first.
type FolderLoaded struct {
	Request LoadFolder
	Rows    []Row
	Total   int // messages in the folder
}

// MessageLoaded is the text of an opened message.
type MessageLoaded struct {
	Folder FolderID
	ID     MessageID
	Body   Body
}

// Failed says that a command did not work.
type Failed struct {
	Cmd  Cmd
	Text string
	// Stale says that the folder the command names has changed, and that what
	// is listed of it no longer holds.
	Stale bool
}

// SetupNeeded says that there is no usable account to load folders from.
type SetupNeeded struct {
	File    string // the file or setting at fault
	Problem string // what is wrong with it
	Fix     string // what to do about it
}

func (Input) msg()         {}
func (Resized) msg()       {}
func (FoldersLoaded) msg() {}
func (FolderLoaded) msg()  {}
func (MessageLoaded) msg() {}
func (Failed) msg()        {}
func (SetupNeeded) msg()   {}

// Pane is one of the three parts of the screen, from left to right.
type Pane int

const (
	PaneFolders Pane = iota
	PaneList
	PaneReader
)

// cursor is the selected item of a list and the first item on screen.
type cursor struct{ selected, top int }

// at selects item i of n and scrolls it into the height that is on screen.
func (c cursor) at(i, n, height int) cursor {
	c.selected = max(min(i, n-1), 0)
	c.top = max(min(c.top, c.selected), c.selected-height+1)
	return c.scroll(0, n, height)
}

// scroll moves the view and leaves the selection.
func (c cursor) scroll(delta, n, height int) cursor {
	c.top = max(min(c.top+delta, n-height), 0)
	return c
}

// status is how the latest request for a pane's data stands. nil is idle.
type status interface{ status() }

type (
	loading struct{}
	failed  struct{ reason string }
)

func (loading) status() {}
func (failed) status()  {}

// reader is the opened message. Its row has no ID when nothing is open.
type reader struct {
	row    Row
	body   Body
	state  status
	scroll int
}

// Model is everything on the screen.
type Model struct {
	size  term.Size
	focus Pane
	help  bool
	error string // shown until the next key

	setup *SetupNeeded // shown in place of the panes

	folders      []Folder
	folder       cursor // the selected folder is the one whose messages are listed
	foldersState status

	rows      []Row
	total     int // messages in the folder, of which rows are the newest
	message   cursor
	listState status
	gen       int // of the latest listing asked for

	open reader // the reader pane can be focused only while this is in use
}

// New is the screen before any mail has arrived.
func New() (Model, []Cmd) {
	return Model{focus: PaneList, foldersState: loading{}}, []Cmd{LoadFolders{}}
}

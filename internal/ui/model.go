// Package ui is the mail screen as a pure function of what happened: Update
// takes input and data, and View draws the result. Anything that has to be
// fetched is asked for with a Cmd.
package ui

import (
	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

type (
	// FolderID names a mail folder.
	FolderID string
	// MessageID names a message within its folder.
	MessageID string
)

// Role is what a folder is for, where a triage key needs to know.
type Role uint8

const (
	RoleOther Role = iota
	RoleArchive
	RoleAll // holds every message, as Gmail's All Mail does
	RoleTrash
	RoleInbox
)

// Flag is a mark on a message.
type Flag uint8

const (
	FlagRead Flag = iota
	FlagStar      // shown as a star, IMAP's \Flagged
)

// Folder is one mail folder in the left column.
type Folder struct {
	ID     FolderID
	Name   string
	Unread int
	Role   Role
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

// Cmd asks the program around the UI to do something. Its outcome comes back
// as a Msg.
type Cmd interface{ cmd() }

// LoadFolders asks for FoldersLoaded, or SetupNeeded.
type LoadFolders struct{}

// LoadFolder asks for FolderLoaded: up to Limit messages of a folder, or of
// those in it that a search matches, leaving out the Offset newest.
type LoadFolder struct {
	ID            FolderID
	Source        Source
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

// LayOut asks for LaidOut: the text of an opened message, Width cells wide,
// with its images no larger than the cells that are to show them.
type LayOut struct {
	Folder FolderID
	ID     MessageID
	Mail   render.Mail
	Raw    []byte // the message as it arrived
	Width  int
	Cell   term.CellSize
	Remote map[string][]byte // the remote images that were fetched, if any were asked for
}

// FetchImages asks for ImagesFetched: the images at URLs, which the sender of
// the message chose.
type FetchImages struct {
	Folder FolderID
	ID     MessageID
	URLs   []string
}

// Rasterize asks for Rasterized: a picture of the HTML of an opened message.
// It replaces the Rasterize before it.
type Rasterize struct {
	Folder FolderID
	ID     MessageID
	Mail   render.Mail
	Width  int     // to lay the page out to, in CSS pixels
	Scale  float64 // screen pixels for each CSS pixel
	Cell   term.CellSize
	Remote bool // load what the page refers to on the web
}

// OpenLink asks for a link to be opened where the user is, and for Opened.
type OpenLink struct{ URL string }

// Copy asks for text to be put on the user's clipboard.
type Copy struct{ Text string }

// SetFlag asks for a flag of a message to be set or cleared.
type SetFlag struct {
	Folder FolderID
	ID     MessageID
	Flag   Flag
	On     bool
}

// Move asks for a message to be moved to another folder.
type Move struct {
	Folder FolderID
	ID     MessageID
	Dest   FolderID
	Unread bool // the message was, when this was asked
}

func (SetFlag) cmd()     {}
func (Move) cmd()        {}
func (LoadFolders) cmd() {}
func (LoadFolder) cmd()  {}
func (OpenMessage) cmd() {}
func (LayOut) cmd()      {}
func (Rasterize) cmd()   {}
func (FetchImages) cmd() {}
func (OpenLink) cmd()    {}
func (Copy) cmd()        {}

// Msg is something that happened.
type Msg interface{ msg() }

// Input is something that the user did.
type Input struct{ Event term.Event }

// Resized gives the screen's size, and that of one of its cells.
type Resized struct {
	Size term.Size
	Cell term.CellSize
}

// FoldersLoaded is every folder. It can arrive again to update the counts.
type FoldersLoaded struct{ Folders []Folder }

// FolderLoaded is the messages that Request asked for, newest first.
type FolderLoaded struct {
	Request LoadFolder
	Rows    []Row
	Total   int // messages in the folder, or that match
}

// MessageLoaded is an opened message.
type MessageLoaded struct {
	Folder FolderID
	ID     MessageID
	Mail   render.Mail
	Raw    []byte // as it arrived
}

// LaidOut is the text that Request asked for, and the lines of its source.
type LaidOut struct {
	Request LayOut
	Doc     render.Doc
	Source  []render.Line
}

// ImagesFetched is the images that Request asked for, by address. Those that
// could not be had are left out.
type ImagesFetched struct {
	Request FetchImages
	Images  map[string][]byte // not nil
}

// Rasterized is the picture that Request asked for, in images to show one under
// another, or why there is none.
type Rasterized struct {
	Request Rasterize
	Bands   []term.Image
	Err     error
}

// Opened is the outcome of an OpenLink.
type Opened struct {
	URL string
	Err error
}

// Changed says that a SetFlag or a Move was done.
type Changed struct{ Cmd Cmd }

// Failed says that a command did not work.
type Failed struct {
	Cmd  Cmd
	Text string
	// Stale says that what is listed no longer holds: the folder that the
	// command names has changed, or the account has. For LoadFolders it is
	// that nothing listed is of the account now set up.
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
func (LaidOut) msg()       {}
func (Rasterized) msg()    {}
func (ImagesFetched) msg() {}
func (Opened) msg()        {}
func (Failed) msg()        {}
func (SetupNeeded) msg()   {}
func (Changed) msg()       {}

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

// origin is who put the list's selection on its message.
type origin uint8

const (
	// byScreen is on opening or listing a folder, or when the message that was
	// selected went.
	byScreen origin = iota
	// byUser is by moving onto the message or acting on it.
	byUser
)

// selection is the message list's cursor. Only when the user put it there is
// its message marked read for being previewed.
type selection struct {
	cursor
	by origin
}

// at selects item i of n, as cursor.at does, and says who did.
func (s selection) at(i, n, height int, by origin) selection {
	return selection{s.cursor.at(i, n, height), by}
}

// scroll moves the view and leaves the selection.
func (s selection) scroll(delta, n, height int) selection {
	s.cursor = s.cursor.scroll(delta, n, height)
	return s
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
	row     Row
	state   status       // of fetching the message
	mail    *render.Mail // nil until it is fetched
	raw     []byte       // of the message, as it arrived
	asked   textShape    // of the latest LayOut, or zero before one
	page    page         // empty until the first LaidOut
	source  []render.Line
	picture picture
	remote  remoteImages
	scroll  [viewModes]int
	link    int // the number, from 1, of the link that the cursor is on; 0 is none
}

// textShape is what a layout of a message depends on besides the message.
type textShape struct {
	width   int
	cell    term.CellSize
	fetched bool // with the remote images
}

// overlay is what takes the keys over the panes. nil is none.
type overlay interface{ overlay() }

type helpOverlay struct{}

func (helpOverlay) overlay() {}
func (picker) overlay()      {}

// Reading names the open message. Both are "" when none is.
func (m Model) Reading() (FolderID, MessageID) {
	if m.open.row.ID == "" {
		return "", ""
	}
	return m.current(), m.open.row.ID
}

// Model is everything on the screen.
type Model struct {
	size    term.Size
	cell    term.CellSize
	focus   Pane
	overlay overlay
	note    string // shown in the key bar until the next key

	setup *SetupNeeded // shown in place of the panes

	folders      []Folder
	folder       cursor // the selected folder is the one whose messages are listed
	foldersState status

	// folders, rows and total are as the server last said. What is on screen
	// has the pending changes made to them.
	pending []change

	source    Source
	rows      []Row
	total     int // messages in the source, of which rows are the newest
	message   selection
	listState status
	gen       int // of the latest listing asked for
	watch     watch

	glance     glance
	keptUnread MessageID // marked unread by hand, while it stays selected
	recent     []fetchedMail

	open      reader   // the message in the reader
	mode      viewMode // of the reader, for every message
	lastImage uint32   // the latest ID given to an image
}

// New is the screen before any mail has arrived.
func New() (Model, []Cmd) {
	return Model{focus: PaneList, foldersState: loading{}, cell: term.CellSize{Width: 8, Height: 16}}, []Cmd{LoadFolders{}}
}

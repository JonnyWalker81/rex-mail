// Package ui is the mail screen as a pure function of what happened: Update
// takes input and data, and View draws the result. Anything that has to be
// fetched is asked for with a Cmd.
package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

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
	RoleDrafts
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
	Key    string // the server's name for it, which outlasts ID
	Name   string
	Unread int
	Role   Role
	Junk   bool // what is in it loads nothing from the web by itself
}

// Row is one message in the list.
type Row struct {
	ID MessageID
	// UIDValidity and UID are the server's name for the message.
	UIDValidity   uint32
	UID           uint32
	From, Subject string
	Date          string // as shown
	Unread        bool
	Flagged       bool
	Answered      bool
	HasAttachment bool
}

// Line is one line of styled text.
type Line []term.Span

// Cmd asks the program around the UI to do something. Its outcome comes back
// as a Msg.
type Cmd interface{ cmd() }

// LoadFolders asks for FoldersLoaded, or SetupNeeded.
type LoadFolders struct {
	Account string // by name; "" is the block's own
	// Switch counts the changes of account. An answer to a lower one is of an
	// account that was left.
	Switch int
	// Fallback takes the first account if there is none of this name.
	Fallback bool
}

// LoadFolder asks for FolderLoaded: up to Limit messages of a folder, or of
// those in it that a search matches, leaving out the Offset newest.
type LoadFolder struct {
	ID            FolderID
	Source        Source
	Offset, Limit int
	// Through asks for more than Limit if it takes that to list this message,
	// unless it is far down the folder.
	Through ServerID
	// Gen counts the listings asked for. A request with a higher one replaces
	// all with a lower one.
	Gen int
}

// ServerID is the server's name for a message of a folder, or zero.
type ServerID struct{ UIDValidity, UID uint32 }

// OpenPlace asks for MessageLoaded for a message that need not be listed.
type OpenPlace struct {
	Folder FolderID
	At     ServerID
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

// CloseBlock asks for the block to be closed, and for Noted if it cannot be.
type CloseBlock struct{}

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

func (CloseBlock) cmd()  {}
func (SetFlag) cmd()     {}
func (Move) cmd()        {}
func (LoadFolders) cmd() {}
func (LoadFolder) cmd()  {}
func (OpenMessage) cmd() {}
func (OpenPlace) cmd()   {}
func (LayOut) cmd()      {}
func (Rasterize) cmd()   {}
func (FetchImages) cmd() {}
func (OpenLink) cmd()    {}
func (Copy) cmd()        {}

// Msg is something that happened.
type Msg interface{ msg() }

// Input is something that the user did.
type Input struct{ Event tea.Msg }

// Resized gives the screen's size, and that of one of its cells.
type Resized struct {
	Size term.Size
	Cell term.CellSize
}

// FoldersLoaded is every folder. It can arrive again to update the counts.
type FoldersLoaded struct {
	Folders  []Folder
	Request  LoadFolders
	Accounts Accounts
	// Uncounted says that the unread counts are missing or out of date, and that
	// the folders come again with them.
	Uncounted bool
}

// FolderLoaded is the messages that Request asked for, newest first.
type FolderLoaded struct {
	Request LoadFolder
	Rows    []Row
	Total   int // messages in the folder, or that match
	// Known says that this is what was last heard of the folder, and that the
	// server's answer follows.
	Known bool
}

// Waiting says what the block's commands have been waiting for, for a while
// now, or nothing once they no longer are.
type Waiting struct{ For string }

// MessageLoaded is an opened message.
type MessageLoaded struct {
	Folder FolderID
	ID     MessageID
	Row    Row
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
// another, with its links, or why there is none.
type Rasterized struct {
	Request Rasterize
	Bands   []term.Image
	Links   []render.PictureLink // of the whole picture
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
	// Gone says that the server no longer has what the command names.
	Gone bool
	// Accounts is given for LoadFolders, to leave a way to another account.
	Accounts Accounts
}

// SetupNeeded says that there is no usable account to load folders from.
type SetupNeeded struct {
	File    string // the file or setting at fault
	Problem string // what is wrong with it
	Fix     string // what to do about it
	Request LoadFolders
	// Accounts is the other accounts, when the file could be read.
	Accounts Accounts
}

func (Input) msg()         {}
func (Resized) msg()       {}
func (FoldersLoaded) msg() {}
func (FolderLoaded) msg()  {}
func (Waiting) msg()       {}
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
	// The user chose it, or it was read already when it was put in the reader.
	chosen bool
	// What the user pressed a key to let load from the web.
	webPicture, webText bool
	remote              remoteImages
	scroll              [viewModes]int
	link                [viewModes]int // the number, from 1, of the link that the cursor is on; 0 is none
	mark                []term.Placed  // shows where the cursor is in the picture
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
	only    *Place // the one message of a block that shows nothing else
	parting bool   // the note says where that block's drafts stay, so q closes it
	overlay overlay
	stray   int    // letters of a label that went before it was typed
	note    string // shown in the key bar until the next key

	setup *SetupNeeded // shown in place of the panes

	accounts Accounts
	account  string // the one switched to, or "" for the block's own
	switches int
	going    *Go // the place on the way to, or nil

	outbox []Outgoing // the drafts, of every account
	looks  int        // the lookAgains asked for

	inboxes map[string]Inbox  // by account, of those watched
	seen    map[string]uint64 // the Arrivals of each when last on screen
	// pausedUntil is when the new-mail mark comes back, or zero.
	pausedUntil time.Time

	folders      []Folder
	folder       cursor // the selected folder is the one whose messages are listed
	foldersState status

	// folders, rows and total are as the server last said. What is on screen
	// has the pending changes made to them.
	pending []change

	source    Source
	rows      []Row
	total     int // messages in the source, of which rows are the newest
	message   cursor
	listState status
	gen       int    // of the latest listing asked for
	listing   bool   // that one is on its way
	missed    bool   // the folder has changed since
	waiting   string // what a load has long been waiting for, or ""
	watch     watch

	glance     glance
	busy       busy
	keptUnread MessageID // marked unread by hand, while it stays selected
	chosen     MessageID // what the user selected last, until it is in the reader
	recent     []fetchedMail

	open      reader   // the message in the reader
	mode      viewMode // of the reader, for every message
	lastImage uint32   // the latest ID given to an image
}

// New is the screen before any mail has arrived.
func New() (Model, []Cmd) {
	return Model{focus: PaneList, foldersState: loading{}, cell: term.CellSize{Width: 8, Height: 16}}, []Cmd{LoadFolders{}}
}

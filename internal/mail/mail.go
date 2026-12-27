// Package mail holds what a mail client shows and does, whatever serves it.
package mail

import (
	"context"
	"errors"
	"time"
)

// Errors a Backend reports. Test for them with errors.Is.
var (
	ErrAuth     = errors.New("authentication failed")
	ErrNotFound = errors.New("no such folder or message")
	// ErrStale means the server renumbered the folder, so the ID no longer
	// names a message. List the folder again.
	ErrStale   = errors.New("folder changed on the server")
	ErrOffline = errors.New("cannot reach the server")
	// ErrRejected means the server refused a recipient, and nothing was sent.
	ErrRejected = errors.New("the server rejected a recipient")
	ErrTooLarge = errors.New("the message is too large for the server")
	// ErrUnconfirmed means a message was handed over and the answer never came,
	// so it may or may not have been sent. Sending again may send it twice.
	ErrUnconfirmed = errors.New("the server did not say whether it took the message")
)

// Role is what a folder is for.
type Role uint8

const (
	RoleNone Role = iota
	RoleInbox
	RoleSent
	RoleDrafts
	RoleTrash
	RoleJunk
	RoleArchive
	RoleAll
	RoleFlagged
)

var roleNames = [...]string{"none", "inbox", "sent", "drafts", "trash", "junk", "archive", "all", "flagged"}

func (r Role) String() string { return roleNames[r] }

// Folder is a mailbox on the server. Name identifies it in Backend calls.
type Folder struct {
	Name   string
	Alias  string // what the user calls it, "" if by Name
	Role   Role
	Unread int
	Total  int
}

// MessageID names one message. A UID means something only inside one folder and
// one UIDValidity epoch of it, so the three travel together.
type MessageID struct {
	Folder      string
	UIDValidity uint32
	UID         uint32
}

// Flags is a set of message flags.
type Flags uint8

const (
	Seen Flags = 1 << iota
	Answered
	Flagged
	Deleted
	Draft
)

// Has reports whether every flag in want is set.
func (f Flags) Has(want Flags) bool { return f&want == want }

// Address is a sender or recipient. Name may be empty.
type Address struct {
	Name  string
	Email string
}

// Summary is what a message list shows. Its text is decoded and free of control
// characters.
type Summary struct {
	ID            MessageID
	From          []Address
	Subject       string
	Date          time.Time // the Date header, or arrival time without one
	Flags         Flags
	HasAttachment bool
}

// Message is a summary plus the message as it arrived.
type Message struct {
	Summary
	Raw []byte // RFC 5322 header and MIME body
}

// Page is a slice of a folder, counted from the newest message.
type Page struct {
	Offset int
	Limit  int
	// Through makes the page long enough to hold this message, if it has a UID
	// and is among the newest Reach. Its Folder is not looked at.
	Through MessageID
}

// Reach is how far down a folder Page.Through is followed.
const Reach = 2000

// Event is a change to a watched folder: Arrived, Expunged, FlagsChanged,
// Inbox, Lost, Reset or Ended.
type Event interface{ event() }

// Arrived says that Count messages have been added to the folder.
type Arrived struct{ Count int }

// Expunged says that messages have been removed from the folder.
type Expunged struct{}

// FlagsChanged gives a message's flags after they changed.
type FlagsChanged struct {
	ID    MessageID
	Flags Flags
}

// Inbox is how a folder watched with WatchInbox stands.
type Inbox struct {
	UIDValidity uint32
	LastUID     uint32 // the highest UID that has been in the folder
	Unread      int
	// Recent is the UIDs of the unread messages that the server received at
	// or after the time given to WatchInbox. Mail that was moved in keeps the
	// time it was first received.
	Recent []uint32
}

// Lost says that the watch lost its connection and is opening another. Reset
// follows once it has one. Err is why another could not be opened yet, if that
// was tried.
type Lost struct{ Err error }

// Reset says that changes may have been missed, or were too many to tell one by
// one, and that message IDs may no longer hold. List the folder again.
type Reset struct{}

// Ended says why a watch stopped by itself. It is the last event.
type Ended struct{ Err error }

func (Arrived) event()      {}
func (Expunged) event()     {}
func (FlagsChanged) event() {}
func (Lost) event()         {}
func (Reset) event()        {}
func (Ended) event()        {}
func (Inbox) event()        {}

// Backend reads, triages and files one account's mail. Calls block until the server
// answers or ctx ends, so pass a ctx with a deadline.
type Backend interface {
	Folders(ctx context.Context) ([]Folder, error)
	// FolderNames is Folders without the counts, and faster.
	FolderNames(ctx context.Context) ([]Folder, error)
	// List returns a page of folder, newest arrival first, and the number of
	// messages in the folder.
	List(ctx context.Context, folder string, page Page) ([]Summary, int, error)
	// Search is List over the messages that match query.
	Search(ctx context.Context, folder string, query Query, page Page) ([]Summary, int, error)
	// Fetch returns a whole message. It does not mark it Seen.
	Fetch(ctx context.Context, id MessageID) (Message, error)
	// SetFlags and Move do nothing to a message that is already gone.
	// SetFlags takes messages of one folder.
	SetFlags(ctx context.Context, ids []MessageID, add, remove Flags) error
	Move(ctx context.Context, id MessageID, dest string) error
	// Remove deletes a message for good, where the server can delete one by
	// itself, and else marks it Deleted. It is for a draft that is replaced.
	Remove(ctx context.Context, id MessageID) error
	// Append puts a whole RFC 5322 message, its lines ending in CR LF, into
	// folder with flags. It is not tried again once the server has been asked.
	Append(ctx context.Context, folder string, message []byte, flags Flags) error
	// Watch reports changes to folder until ctx ends, so give it a ctx without
	// a deadline. The channel is closed when the watch is over: after ctx ends
	// or Close, or after an Ended event.
	Watch(ctx context.Context, folder string) (<-chan Event, error)
	// WatchInbox is Watch for a folder of which only the unread mail matters.
	// It sends an Inbox once watching, after each reconnect and after each
	// change, in place of Arrived, Expunged and FlagsChanged.
	WatchInbox(ctx context.Context, folder string, since time.Time) (<-chan Event, error)
	Close() error
}

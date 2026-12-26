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
	Name      string
	Delimiter rune // separates levels in Name; 0 if the server has none
	Role      Role
	Unread    int
	Total     int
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
	To            []Address
	Subject       string
	Date          time.Time // the Date header, or arrival time without one
	Flags         Flags
	Size          int64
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
}

// Backend reads and triages one account's mail. Calls block until the server
// answers or ctx ends, so pass a ctx with a deadline.
type Backend interface {
	Folders(ctx context.Context) ([]Folder, error)
	// List returns a page of folder, newest arrival first, and the number of
	// messages in the folder.
	List(ctx context.Context, folder string, page Page) ([]Summary, int, error)
	// Search is List over the messages that match query.
	Search(ctx context.Context, folder string, query Query, page Page) ([]Summary, int, error)
	// Fetch returns a whole message. It does not mark it Seen.
	Fetch(ctx context.Context, id MessageID) (Message, error)
	// SetFlags and Move skip messages that are already gone.
	SetFlags(ctx context.Context, ids []MessageID, add, remove Flags) error
	Move(ctx context.Context, ids []MessageID, dest string) error
	Close() error
}

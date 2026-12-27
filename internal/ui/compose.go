package ui

import "rex-mail/internal/mail"

// Writing mail. The block asks for a draft, has it edited in a terminal of its
// own, and shows what came back for the user to decide on.

// ComposeKind is what a new draft starts from.
type ComposeKind uint8

const (
	ComposeNew ComposeKind = iota
	ComposeReply
	ComposeReplyAll
	ComposeForward
	ComposeContinue // go on with a message of the drafts folder
)

// Compose asks for a draft of the account on screen, and for DraftMade or
// Noted. ID names the message answered or forwarded.
type Compose struct {
	Kind   ComposeKind
	Folder FolderID
	ID     MessageID
	// Text is what a quick reply says. A draft made with it needs no editor, so
	// it is answered with ShowDraft.
	Text string
}

// QuickReply is a reply to the message that the user is on, typed at a prompt
// outside the block.
type QuickReply struct{ Text string }

// DraftMade says that a draft asked for is there to be edited.
type DraftMade struct{ ID string }

// DraftAct is something to do with a draft.
type DraftAct uint8

const (
	DraftEdit    DraftAct = iota // open it in an editor
	DraftDiscard                 // throw it away
	DraftSend                    // send what was read as Rev, once the undo window is over
	DraftSendNow                 // end the undo window, or the wait for the next attempt
	DraftCheck                   // look whether something else has written to it
	DraftReread                  // take it as it is on disk now, from its editor too
	DraftUndo                    // take a send back
	DraftSave                    // put it in the drafts folder
	DraftAttach                  // add the file at Path
	DraftDetach                  // take off the attachment at Index
)

// DraftDo asks for something to be done with a draft, and for Noted if it
// cannot be.
type DraftDo struct {
	ID    string
	Act   DraftAct
	Rev   string
	Path  string
	Index int
}

// OutgoingState is how far a draft has come.
type OutgoingState string

const (
	OutgoingEditing OutgoingState = "editing"
	OutgoingReview  OutgoingState = "review"
	OutgoingQueued  OutgoingState = "queued"
	OutgoingSending OutgoingState = "sending"
	OutgoingSent    OutgoingState = "sent"
	OutgoingSaving  OutgoingState = "saving"
)

// Attached is a file that goes with a draft.
type Attached struct {
	Name string
	Size int64 // -1 when it is not known
}

// Outgoing is one message being written, as the screen shows it.
type Outgoing struct {
	ID      string
	State   OutgoingState
	Account string
	From    mail.Address
	// To, Cc and Bcc are the envelope that the message is sent with.
	To, Cc, Bcc []mail.Address
	Subject     string
	Attachments []Attached
	Preview     []string // the first lines of the body
	More        int      // the lines after those
	// Wait is the seconds left to take a send back in, 0 when there are none.
	Wait int
	// Stuck says that it was sent and no copy could be saved.
	Stuck   bool
	Invalid string // why it cannot be sent as it is
	Warning string // what to look at before sending
	// Rev stands for all that is shown of the message.
	Rev string
	// Changed says that something else has written to it since it was read.
	Changed bool
	Problem string // why it has not gone
	// ReadOnly is why nothing can be done to it here, or "".
	ReadOnly string
	// Here says that it is this block's: the one it was last edited in or sent
	// from.
	Here bool
}

// Outbox is every draft there is, of every account.
type Outbox struct{ Items []Outgoing }

func (Compose) cmd()    {}
func (DraftDo) cmd()    {}
func (DraftMade) msg()  {}
func (QuickReply) msg() {}
func (Outbox) msg()     {}

// Drafts is every message being written.
func (m Model) Drafts() []Outgoing { return m.outbox }

// undoable is the send that can still be taken back.
func (m Model) undoable() (Outgoing, bool) {
	for _, o := range m.outbox {
		if o.State == OutgoingQueued && o.Wait > 0 && o.ReadOnly == "" {
			return o, true
		}
	}
	return Outgoing{}, false
}

func (m Model) undoSend() (Model, []Cmd) {
	o, ok := m.undoable()
	if !ok {
		m.note = "There is no send to take back."
		return m, nil
	}
	return m, []Cmd{DraftDo{ID: o.ID, Act: DraftUndo}}
}

func (m Model) inDrafts() bool {
	return m.folder.selected < len(m.folders) && m.folders[m.folder.selected].Role == RoleDrafts
}

// compose asks for a draft. All but a new one are about the current message.
func (m Model) compose(kind ComposeKind) (Model, []Cmd) {
	if m.accounts.Current == "" {
		return m, nil
	}
	// In the drafts folder, c goes on with the draft that it is on.
	if _, _, ok := m.currentRow(); ok && kind == ComposeNew && m.inDrafts() {
		kind = ComposeContinue
	}
	cmd := Compose{Kind: kind, Folder: m.current()}
	if kind != ComposeNew {
		row, _, ok := m.currentRow()
		if !ok {
			m.note = "There is no message to answer or forward."
			return m, nil
		}
		cmd.ID = row.ID
	}
	return m, []Cmd{cmd}
}

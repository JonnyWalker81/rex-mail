package ui

// Writing mail. The block asks for a draft, has it edited in a terminal of its
// own, and shows what came back for the user to decide on.

// ComposeKind is what a new draft starts from.
type ComposeKind uint8

const (
	ComposeNew ComposeKind = iota
	ComposeReply
	ComposeReplyAll
	ComposeForward
)

// Compose asks for a draft of the account on screen, and for DraftMade or
// Noted. ID names the message answered or forwarded.
type Compose struct {
	Kind   ComposeKind
	Folder FolderID
	ID     MessageID
}

// DraftMade says that a draft asked for is there to be edited.
type DraftMade struct{ ID string }

// DraftAct is something to do with a draft.
type DraftAct uint8

const (
	DraftEdit    DraftAct = iota // open it in an editor
	DraftDiscard                 // throw it away
)

// DraftDo asks for something to be done with a draft, and for Noted if it
// cannot be.
type DraftDo struct {
	ID  string
	Act DraftAct
}

// OutgoingState is how far a draft has come.
type OutgoingState string

const (
	OutgoingEditing OutgoingState = "editing"
	OutgoingReview  OutgoingState = "review"
)

// Attached is a file that goes with a draft.
type Attached struct {
	Name string
	Size int64 // -1 when it is not known
}

// Outgoing is one message being written, as the screen shows it.
type Outgoing struct {
	ID                         string
	State                      OutgoingState
	Account                    string
	From, To, Cc, Bcc, Subject string
	Attachments                []Attached
	Preview                    []string // the first lines of the body
	Invalid                    string   // why it cannot be sent as it is
	Warning                    string   // what to look at before sending
	Problem                    string   // why it has not gone
}

// Outbox is every draft there is, of every account.
type Outbox struct{ Items []Outgoing }

func (Compose) cmd()   {}
func (DraftDo) cmd()   {}
func (DraftMade) msg() {}
func (Outbox) msg()    {}

// Drafts is every message being written.
func (m Model) Drafts() []Outgoing { return m.outbox }

// compose asks for a draft. All but a new one are about the current message.
func (m Model) compose(kind ComposeKind) (Model, []Cmd) {
	if m.accounts.Current == "" {
		return m, nil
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

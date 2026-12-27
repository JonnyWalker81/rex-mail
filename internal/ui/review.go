package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"rex-mail/internal/term"
)

// The review pane takes the place of the reader and shows a draft back from its
// editor. Nothing happens to the draft but by a key pressed on it.

// reviewBox is the review pane of one draft.
type reviewBox struct {
	id string
	// discard says that d was pressed once, and a second one discards.
	discard bool
	// sending says that y was pressed, and the message is being built.
	sending bool
	watched bool // a lookAgain is on its way

	selected int // the attachment that x takes off
	// path is where the file to attach is written, while it is asked for.
	path *field
}

func (reviewBox) overlay() {}

// ShowDraft asks for a draft to be put before the user.
type ShowDraft struct{ ID string }

func (ShowDraft) msg() {}

func (m Model) draftByID(id string) (Outgoing, bool) {
	i := slices.IndexFunc(m.outbox, func(o Outgoing) bool { return o.ID == id })
	if i < 0 {
		return Outgoing{}, false
	}
	return m.outbox[i], true
}

// showDraft opens the review pane, unless the user is busy with something else.
func (m Model) showDraft(id string) Model {
	if _, ok := m.draftByID(id); !ok {
		return m
	}
	switch box := m.overlay.(type) {
	case nil, helpOverlay:
		m.overlay = reviewBox{id: id}
	case reviewBox:
		if box.id != id {
			m.note = "Another draft is waiting for review. O lists it."
		}
	default:
		m.note = "A draft is waiting for review. O lists it."
	}
	return m
}

// outboxChanged takes in the drafts, and closes a pane whose draft has gone.
func (m Model) outboxChanged(items []Outgoing) Model {
	m.outbox = items
	if _, ok := m.overlay.(outboxBox); ok && len(m.waiting()) == 0 {
		m.overlay = nil
	}
	if box, ok := m.overlay.(reviewBox); ok {
		draft, ok := m.draftByID(box.id)
		if !ok || box.sending && draft.State != OutgoingReview {
			m.overlay = nil
			return m
		}
		box.sending = false
		m.overlay = box
	}
	return m
}

// lookAgain is the time to look whether the draft of the review pane has been
// written to. Only the latest one asked for counts.
type lookAgain struct{ n int }

func (lookAgain) msg() {}

// watchDraft has the draft looked at every second while its pane is open.
func (m Model) watchDraft() (Model, []Cmd) {
	box, ok := m.overlay.(reviewBox)
	if !ok || box.watched {
		return m, nil
	}
	m.looks++
	box.watched = true
	m.overlay = box
	return m, []Cmd{After{Delay: time.Second, Msg: lookAgain{m.looks}}}
}

func (m Model) lookAtDraft(msg lookAgain) (Model, []Cmd) {
	box, ok := m.overlay.(reviewBox)
	if !ok || msg.n != m.looks {
		return m, nil
	}
	box.watched = false
	m.overlay = box
	return m, []Cmd{DraftDo{ID: box.id, Act: DraftCheck}}
}

// open reports whether the user can still do something with the draft.
func (o Outgoing) open() bool {
	return o.State == OutgoingReview || o.State == OutgoingQueued || o.Stuck
}

// reviewKey is a key pressed on the review pane.
func (m Model) reviewKey(box reviewBox, k term.Key) (Model, []Cmd) {
	draft, ok := m.draftByID(box.id)
	if ok && box.path != nil {
		return m.pathKey(box, k)
	}
	if !ok || k.Code == term.KeyEscape || k.Rune == 'q' {
		m.overlay = nil
		return m, nil
	}
	armed := box.discard
	box.discard = false
	m.overlay = box
	if k.Mods != 0 || !draft.open() {
		return m, nil
	}
	do := func(act DraftAct) (Model, []Cmd) { return m, []Cmd{DraftDo{ID: box.id, Act: act}} }
	if draft.Stuck && k.Rune != 'd' {
		return m, nil
	}
	switch k.Rune {
	case 'y':
		switch {
		case draft.State == OutgoingQueued:
			m.overlay = nil
			return do(DraftSendNow)
		case box.sending:
			return m, nil
		case draft.Changed:
			m.note = "It changed on disk after you read it. Press r to read it again, or e to edit it."
			return m, nil
		case draft.Invalid != "":
			m.note = "It cannot be sent as it is: " + draft.Invalid
			return m, nil
		}
		// The pane stays until the message is built, for that may fail.
		box.sending = true
		m.overlay = box
		return m, []Cmd{DraftDo{ID: box.id, Act: DraftSend, Rev: draft.Rev}}
	case 'r':
		if draft.Changed {
			return do(DraftReread)
		}
	case 'a', 'x', 'j', 'k':
		if draft.State != OutgoingReview {
			return m, nil
		}
		last := len(draft.Attachments) - 1
		box.selected = max(min(box.selected, last), 0)
		switch {
		case k.Rune == 'a':
			box.path = &field{}
		case k.Rune == 'j':
			box.selected = max(min(box.selected+1, last), 0)
		case k.Rune == 'k':
			box.selected = max(box.selected-1, 0)
		case last >= 0:
			m.overlay = box
			return m, []Cmd{DraftDo{ID: box.id, Act: DraftDetach, Index: box.selected}}
		}
		m.overlay = box
	case 's':
		m.overlay = nil
		return do(DraftSave)
	case 'e':
		m.overlay = nil
		return do(DraftEdit)
	case 'd':
		if armed {
			return do(DraftDiscard)
		}
		box.discard = true
		m.overlay = box
		m.note = "Press d again to discard this draft."
	}
	return m, nil
}

// pathKey is a key pressed while the path of a file to attach is written.
func (m Model) pathKey(box reviewBox, k term.Key) (Model, []Cmd) {
	switch k.Code {
	case term.KeyEscape:
		box.path = nil
	case term.KeyEnter:
		path := box.path.before + box.path.after
		box.path = nil
		m.overlay = box
		if path == "" {
			return m, nil
		}
		return m, []Cmd{DraftDo{ID: box.id, Act: DraftAttach, Path: path}}
	default:
		next := box.path.key(k)
		box.path = &next
	}
	m.overlay = box
	return m, nil
}

// reviewHints is the keys of the review pane.
func reviewHints(draft Outgoing) string {
	switch {
	case draft.Stuck:
		return "d remove  esc close"
	case draft.State == OutgoingQueued:
		return "y send now  e edit  s save  d discard  esc leave queued"
	case draft.State != OutgoingReview:
		return "esc close"
	case draft.Changed:
		return "r read it again  e edit  d discard  esc later"
	}
	return "y send  e edit  s save draft  a attach  x remove  d discard  esc later"
}

// viewReview draws the draft over r.
func viewReview(r term.Region, box reviewBox, draft Outgoing) {
	r.Fill(term.Style{})
	width := r.Size().Columns - 2*margin
	r.Print(margin, 0, term.Span{Text: term.Truncate("Review · "+draft.Account, width), Style: focused})
	y := titleRows
	field := func(name, value string) {
		if value != "" {
			r.Print(margin, y, term.Span{Text: term.Truncate(fmt.Sprintf("%-9s%s", name+":", value), width), Style: bold})
			y++
		}
	}
	field("From", draft.From)
	field("To", draft.To)
	field("Cc", draft.Cc)
	field("Bcc", draft.Bcc)
	field("Subject", draft.Subject)
	for i, a := range draft.Attachments {
		style := term.Style{Inverse: len(draft.Attachments) > 1 && i == min(box.selected, len(draft.Attachments)-1)}
		r.Print(margin, y, term.Span{Text: term.Truncate(attachmentLine(a), width), Style: style})
		y++
	}
	if box.path != nil {
		// The end of a long path is what is being written.
		label := "Attach file: "
		shown := []rune(box.path.before + "▏" + box.path.after)
		for len(shown) > 0 && term.Width(label+string(shown)) > width {
			shown = shown[1:]
		}
		r.Print(margin, y, term.Span{Text: label + string(shown), Style: bold})
		y++
	}
	if draft.State != OutgoingReview {
		y = paragraph(r, margin, y, width, "In the outbox: "+outboxState(draft), dim)
	}
	if draft.Changed {
		y = paragraph(r, margin, y, width, "! Changed on disk after you read it. Press r to read it again, or e to edit it.", bold)
	}
	for _, problem := range []string{draft.Invalid, draft.Warning, draft.Problem} {
		if problem != "" {
			y = paragraph(r, margin, y, width, "! "+problem, bold)
		}
	}
	r.Print(margin, y, term.Span{Text: strings.Repeat("─", max(width, 0)), Style: dim})
	y++
	for _, line := range draft.Preview {
		r.Print(margin, y, term.Span{Text: term.Truncate(line, width)})
		y++
	}
}

func attachmentLine(a Attached) string {
	if a.Size < 0 {
		return "📎 " + a.Name
	}
	return "📎 " + a.Name + "  " + shownSize(int(a.Size))
}

// ShortAddress is an address in at most width cells. What is cut is its start,
// never the end of the domain, which says where the mail goes.
func ShortAddress(email string, width int) string {
	// Only ASCII addresses are written to.
	if len(email) <= width {
		return email
	}
	local, domain, _ := strings.Cut(email, "@")
	if room := width - len(domain) - len("@"); room > 1 {
		return local[:room-1] + "…@" + domain
	}
	return "…" + email[len(email)-max(width-1, 0):]
}

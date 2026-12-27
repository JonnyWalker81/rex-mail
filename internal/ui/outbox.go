package ui

import (
	"fmt"
	"slices"

	"rex-mail/internal/term"
)

// The Outbox is every message that was written and has not gone. A row of the
// folder pane counts them while there are any, and O lists them.

// outboxBox is the list of them.
type outboxBox struct {
	selected int
	discard  bool // d was pressed once
}

func (outboxBox) overlay() {}

// waiting is the drafts that are listed: all but those an editor has.
func (m Model) waiting() []Outgoing {
	return slices.DeleteFunc(slices.Clone(m.outbox), func(o Outgoing) bool { return o.State == OutgoingEditing })
}

func (m Model) openOutbox() Model {
	if len(m.waiting()) == 0 {
		m.note = "The outbox is empty."
		return m
	}
	m.overlay = outboxBox{}
	return m
}

func (m Model) outboxKey(box outboxBox, k term.Key) (Model, []Cmd) {
	items := m.waiting()
	if k.Code == term.KeyEscape || k.Rune == 'q' || len(items) == 0 {
		m.overlay = nil
		return m, nil
	}
	armed := box.discard
	box.discard = false
	box.selected = min(box.selected, len(items)-1)
	switch {
	case k.Mods != 0:
	case k.Code == term.KeyDown || k.Rune == 'j':
		box.selected = min(box.selected+1, len(items)-1)
	case k.Code == term.KeyUp || k.Rune == 'k':
		box.selected = max(box.selected-1, 0)
	case k.Code == term.KeyEnter:
		m.overlay = reviewBox{id: items[box.selected].ID}
		return m, nil
	case k.Rune == 'd':
		if o := items[box.selected]; armed && o.State != OutgoingSending {
			m.overlay = box
			return m, []Cmd{DraftDo{ID: o.ID, Act: DraftDiscard}}
		}
		box.discard = true
		m.note = "Press d again to discard it."
	}
	m.overlay = box
	return m, nil
}

// outboxState is a few words on how a listed draft stands.
func outboxState(o Outgoing) string {
	switch {
	case o.Stuck:
		return "sent, no copy"
	case o.State == OutgoingSent:
		return "sent, filing"
	case o.State == OutgoingSaving:
		return "saving"
	case o.State == OutgoingSending:
		return "sending"
	case o.State == OutgoingQueued:
		return "queued"
	case o.Problem != "":
		return "not sent"
	}
	return "draft"
}

func (m Model) viewOutbox(screen term.Region, box outboxBox) {
	items := m.waiting()
	height := max(min(len(items), screen.Size().Rows-4), 1)
	const least = 12 // of the subject
	width := max(min(screen.Size().Columns-2, 80), boxWidth)
	title := "Outbox"
	if why := items[0].ReadOnly; why != "" {
		title += ": " + why
	}
	r := viewBoxOf(screen, term.Truncate(title, width-6), height, width)
	top := max(box.selected-height+1, 0)
	for y, i := 1, top; y <= height && i < len(items); y, i = y+1, i+1 {
		style, marker := term.Style{}, " "
		if i == box.selected {
			style.Inverse, marker = true, "▸"
		}
		row := r.Sub(1, y, term.Size{Columns: width - 2, Rows: 1})
		row.Fill(style)
		state := outboxState(items[i])
		row.Print(0, 0, term.Span{Text: marker, Style: style})
		room := width - 6 - len(state)
		to := " · to " + NameRecipients(items[i].recipients(), room-least-len(" · to "))
		row.Print(2, 0, term.Span{Text: term.Truncate(items[i].Subject, room-term.Width(to)) + to, Style: style})
		row.Print(width-3-len(state), 0, term.Span{Text: state, Style: style})
	}
}

// viewOutboxRow draws the last row of the folder pane while anything waits.
func (m Model) viewOutboxRow(r term.Region) {
	if n := len(m.waiting()); n > 0 {
		y := r.Size().Rows - 1
		r.Sub(0, y, term.Size{Columns: r.Size().Columns, Rows: 1}).Fill(term.Style{})
		r.Print(2, y, term.Span{Text: fmt.Sprintf("Outbox %d", n), Style: bold})
		r.Print(r.Size().Columns-margin-1, y, term.Span{Text: "O", Style: dim})
	}
}

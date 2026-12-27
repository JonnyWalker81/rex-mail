package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"rex-mail/internal/mail"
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

	top  int // the first line on screen
	seen int // the lines with recipients that have been on screen, from the first

	selected int // the attachment that x takes off
	// path is where the file to attach is written, while it is asked for.
	path *field
}

func (reviewBox) overlay() {}

// ShowDraft asks for a draft to be put before the user, with a note if there is
// something to say of it.
type ShowDraft struct{ ID, Note string }

func (ShowDraft) msg() {}

func (m Model) draftByID(id string) (Outgoing, bool) {
	i := slices.IndexFunc(m.outbox, func(o Outgoing) bool { return o.ID == id })
	if i < 0 {
		return Outgoing{}, false
	}
	return m.outbox[i], true
}

// showDraft opens the review pane, unless the user is busy with something else.
func (m Model) showDraft(id, note string) Model {
	if _, ok := m.draftByID(id); !ok {
		return m
	}
	switch box := m.overlay.(type) {
	case nil, helpOverlay:
		m.overlay = reviewBox{id: id}
		m.note = note // never an old one, which can say that another draft was sent
	case reviewBox:
		if box.id != id {
			m.note = "Another draft is waiting for review. " + m.whereListed()
		}
	default:
		m.note = "A draft is waiting for review. " + m.whereListed()
	}
	return m
}

// outboxChanged takes in the drafts, and closes a pane whose draft has gone.
func (m Model) outboxChanged(items []Outgoing) Model {
	before := m
	m.outbox = items
	if _, ok := m.overlay.(outboxBox); ok && len(m.outbox) == 0 {
		m.overlay = nil
	}
	if box, ok := m.overlay.(reviewBox); ok {
		draft, ok := m.draftByID(box.id)
		if !ok || box.sending && draft.State != OutgoingReview {
			m.overlay = nil
			return m
		}
		box.sending = false
		if was, _ := before.draftByID(box.id); !slices.Equal(was.recipients(), draft.recipients()) {
			box.top, box.seen = 0, 0
		}
		m = m.scrollReview(box, 0)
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
	return o.ReadOnly == "" && (o.State == OutgoingReview || o.State == OutgoingQueued || o.Stuck)
}

// reviewKey is a key pressed on the review pane.
func (m Model) reviewKey(box reviewBox, k tea.KeyPressMsg) (Model, []Cmd) {
	draft, ok := m.draftByID(box.id)
	if ok && box.path != nil {
		return m.pathKey(box, k)
	}
	if !ok || k.Code == tea.KeyEscape || is(k, 'q') {
		return m.leaveReview(), nil
	}
	armed := box.discard
	box.discard = false
	m.overlay = box
	step, scrolled := scrollKey(k, m.reviewHeight())
	switch {
	case scrolled:
	case k.Mod != 0:
		return m, nil
	case k.Text == "j" || k.Code == tea.KeyDown:
		step = 1
	case k.Text == "k" || k.Code == tea.KeyUp:
		step = -1
	}
	if step != 0 {
		return m.scrollReview(box, step), nil
	}
	if k.Code == tea.KeyTab {
		return m.nextAttachment(box, draft), nil
	}
	if draft.State == OutgoingEditing && draft.ReadOnly == "" && k.Text == "r" {
		return m, []Cmd{DraftDo{ID: box.id, Act: DraftReread}}
	}
	if !draft.open() {
		return m, nil
	}
	do := func(act DraftAct) (Model, []Cmd) { return m, []Cmd{DraftDo{ID: box.id, Act: act}} }
	if draft.Stuck && k.Text != "d" {
		return m, nil
	}
	switch k.Text {
	case "y":
		unseen := m.unseen(box, draft)
		switch {
		case unseen > 0:
			m.note = fmt.Sprintf("%d of %d recipients have not been on screen yet. Scroll down with j first.", unseen, len(draft.recipients()))
			return m, nil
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
	case "r":
		if draft.Changed {
			return do(DraftReread)
		}
	case "a", "x":
		if draft.State != OutgoingReview {
			return m, nil
		}
		if k.Text == "a" {
			box.path = &field{}
			m.overlay = box
		} else if last := len(draft.Attachments) - 1; last >= 0 {
			return m, []Cmd{DraftDo{ID: box.id, Act: DraftDetach, Index: min(box.selected, last)}}
		}
	case "s":
		m.overlay = nil
		return do(DraftSave)
	case "e":
		m.overlay = nil
		return do(DraftEdit)
	case "d":
		if armed {
			return do(DraftDiscard)
		}
		box.discard = true
		m.overlay = box
		m.note = "Press d again to discard this draft."
	}
	return m, nil
}

// nextAttachment moves the choice of what x takes off, and shows it.
func (m Model) nextAttachment(box reviewBox, draft Outgoing) Model {
	n := len(draft.Attachments)
	if n == 0 {
		return m
	}
	box.selected = (min(box.selected, n-1) + 1) % n
	lines := reviewLines(box, draft, m.reviewWidth())
	at := slices.IndexFunc(lines, func(l reviewLine) bool { return l.attachment == box.selected+1 })
	return m.scrollReview(box, cursor{top: box.top}.at(at, len(lines), m.reviewHeight()).top-box.top)
}

// pathKey is a key pressed while the path of a file to attach is written.
func (m Model) pathKey(box reviewBox, k tea.KeyPressMsg) (Model, []Cmd) {
	switch k.Code {
	case tea.KeyEscape:
		box.path = nil
	case tea.KeyEnter:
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
	case draft.ReadOnly != "":
		return "j/k scroll  esc close"
	case draft.Stuck:
		return "d remove  esc close"
	case draft.State == OutgoingQueued:
		return "y send now  e edit  s save  d discard  esc leave queued"
	case draft.State == OutgoingEditing:
		return "r take it back from its editor  j/k scroll  esc close"
	case draft.State != OutgoingReview:
		return "j/k scroll  esc close"
	case draft.Changed:
		return "r read it again  e edit  d discard  esc later"
	}
	return "y send  e edit  s save draft  a attach  x remove  d discard  j/k scroll  esc later"
}

// reviewWidth is the cells that a line of the review pane has.
func (m Model) reviewWidth() int { return m.layout(m.size).reader.size.Columns - 2*margin }

// reviewHeight is how many lines of a draft the review pane has under its title.
func (m Model) reviewHeight() int { return max(m.layout(m.size).reader.size.Rows-titleRows, 1) }

// reviewLines is all that the pane shows of a draft, of which its height is on
// screen at a time. What is wrong comes first.
func reviewLines(box reviewBox, draft Outgoing, width int) []reviewLine {
	var out []reviewLine
	add := func(text string, style term.Style) {
		for _, line := range wrap(Line{{Text: text, Style: style}}, width) {
			out = append(out, reviewLine{spans: line})
		}
	}
	if draft.State != OutgoingReview {
		add("In the outbox: "+outboxState(draft), dim)
	}
	if draft.Changed {
		add("! Changed on disk after you read it. Press r to read it again, or e to edit it.", bold)
	}
	for _, problem := range []string{draft.ReadOnly, draft.Invalid, draft.Warning, draft.Problem} {
		if problem != "" {
			add("! "+problem, bold)
		}
	}
	if draft.From.Email != "" {
		for i, row := range addressRows(draft.From, width-labelWidth) {
			label := []string{"From:", ""}[min(i, 1)]
			out = append(out, reviewLine{spans: append([]term.Span{{Text: fmt.Sprintf("%-*s", labelWidth, label)}}, row...)})
		}
	}
	number := 1
	for _, field := range []struct {
		label string
		list  []mail.Address
	}{{"To", draft.To}, {"Cc", draft.Cc}, {"Bcc", draft.Bcc}} {
		out = append(out, addressLines(field.label, field.list, number, width)...)
		number += len(field.list)
	}
	if draft.Subject != "" {
		add(fmt.Sprintf("%-*s%s", labelWidth, "Subject:", draft.Subject), bold)
	}
	for i, a := range draft.Attachments {
		var style term.Style
		if len(draft.Attachments) > 1 && i == min(box.selected, len(draft.Attachments)-1) {
			style = selected
		}
		out = append(out, reviewLine{spans: []term.Span{{Text: term.Truncate(attachmentLine(a), width), Style: style}}, attachment: i + 1})
	}
	add(strings.Repeat("─", max(width, 0)), dim)
	for _, line := range draft.Preview {
		add(line, term.Style{})
	}
	if draft.More > 0 {
		add(fmt.Sprintf("… and %d more lines. e shows them.", draft.More), dim)
	}
	return out
}

// rows is how many of height rows show the lines: the path of a file to attach
// takes the last one.
func (box reviewBox) rows(height int) int {
	if box.path != nil {
		return height - 1
	}
	return height
}

// scrollReview moves the pane's lines, by no more than its height.
func (m Model) scrollReview(box reviewBox, delta int) Model {
	draft, _ := m.draftByID(box.id)
	height := m.reviewHeight()
	last := len(reviewLines(box, draft, m.reviewWidth())) - height
	box.top = max(min(box.top+max(min(delta, height), -height), last), 0)
	m.overlay = box
	return m
}

// Shown takes note of the recipients that have been on screen. It is called once
// the screen has been drawn, for a key can be typed ahead of that.
func (m Model) Shown() Model {
	box, ok := m.overlay.(reviewBox)
	draft, found := m.draftByID(box.id)
	if !ok || !found {
		return m
	}
	// What viewReview draws, which is nothing in a pane too short for a line.
	drawn := max(m.layout(m.size).reader.size.Rows-titleRows, 0)
	row := 0 // of those that give a recipient
	width := m.reviewWidth()
	for i, line := range reviewLines(box, draft, width) {
		if line.recipient == 0 {
			continue
		}
		if onScreen := i >= box.top && i < box.top+box.rows(drawn); onScreen && line.width() <= width && row == box.seen {
			box.seen++
		}
		row++
	}
	m.overlay = box
	return m
}

// unseen is how many recipients have not been on screen whole.
func (m Model) unseen(box reviewBox, draft Outgoing) int {
	row, unseen := 0, map[int]bool{}
	for _, line := range reviewLines(box, draft, m.reviewWidth()) {
		if line.recipient == 0 {
			continue
		}
		if row >= box.seen {
			unseen[line.recipient] = true
		}
		row++
	}
	return len(unseen)
}

// viewReview draws the draft over r.
func viewReview(r term.Region, box reviewBox, draft Outgoing) {
	r.Fill(term.Style{})
	width := r.Size().Columns - 2*margin
	lines, height := reviewLines(box, draft, width), max(r.Size().Rows-titleRows, 0)
	title := "Review · " + draft.Account
	if below := len(lines) - box.top - height; below > 0 || box.top > 0 {
		title += fmt.Sprintf(" · lines %d to %d of %d, j k scroll", box.top+1, min(box.top+height, len(lines)), len(lines))
	}
	r.Print(margin, 0, term.Span{Text: term.Truncate(title, width), Style: focused})
	for y := range box.rows(height) {
		if i := box.top + y; i < len(lines) {
			r.Print(margin, titleRows+y, lines[i].spans...)
		}
	}
	if box.path != nil {
		// The end of a long path is what is being written.
		label := "Attach file: "
		shown := []rune(box.path.before + "▏" + box.path.after)
		for len(shown) > 0 && term.Width(label+string(shown)) > width {
			shown = shown[1:]
		}
		r.Print(margin, height, term.Span{Text: label + string(shown), Style: bold})
	}
}

func attachmentLine(a Attached) string {
	if a.Size < 0 {
		return "📎 " + a.Name
	}
	return "📎 " + a.Name + "  " + shownSize(int(a.Size))
}

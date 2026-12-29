package ui

import (
	"fmt"
	"strings"

	"rex-mail/internal/term"
)

const (
	// A screen narrower than this shows one pane at a time.
	narrowBelow = 100
	folderWidth = 22

	titleRows = 1 // above the items of a list pane or the text of a message
	margin    = 1 // left and right of text
)

// The colours of the UI are all here. Text is in the terminal's own unless it is
// one of these.
var (
	dim       = term.Style{Dim: true}
	bold      = term.Style{Bold: true}
	focused   = term.Style{Bold: true, FG: term.Palette(6)}
	notice    = term.Style{FG: term.Palette(3)}
	bar       = term.Style{Inverse: true}
	selected  = term.Style{Inverse: true}
	unfocused = term.Style{BG: term.Palette(8)} // the selection of a pane without the focus
)

type rect struct {
	x, y int
	size term.Size
}

func (r rect) contains(x, y int) bool {
	return x >= r.x && y >= r.y && x < r.x+r.size.Columns && y < r.y+r.size.Rows
}

// layout is where the panes are. On a narrow screen they share one place, and
// the focused one is shown.
type layout struct {
	narrow                bool
	folders, list, reader rect
}

func layoutFor(size term.Size) layout {
	height := max(size.Rows-1, 0) // the last row is the key bar
	if size.Columns < narrowBelow {
		all := rect{size: term.Size{Columns: size.Columns, Rows: height}}
		return layout{narrow: true, folders: all, list: all, reader: all}
	}
	x := folderWidth + 1 // a column for the divider
	right := size.Columns - x
	list := max(height*2/5, 4)
	return layout{
		folders: rect{size: term.Size{Columns: folderWidth, Rows: height}},
		list:    rect{x: x, size: term.Size{Columns: right, Rows: list}},
		reader:  rect{x: x, y: list + 1, size: term.Size{Columns: right, Rows: max(height-list-1, 0)}},
	}
}

// View draws m on a screen of the given size.
func View(m Model, size term.Size) *term.Screen {
	screen := term.NewScreen(size)
	all := screen.All()
	l := m.layout(size)
	region := func(r rect) term.Region { return all.Sub(r.x, r.y, r.size) }

	if m.setup != nil {
		m.viewSetup(all.Sub(0, 0, term.Size{Columns: size.Columns, Rows: size.Rows - 1}))
	}

	panes := [...]struct {
		at   rect
		draw func(term.Region, bool)
	}{{l.folders, m.viewFolders}, {l.list, m.viewList}, {l.reader, m.viewReader}}
	switch {
	case m.setup != nil:
	case l.narrow:
		panes[m.focus].draw(region(panes[m.focus].at), true)
	default:
		for _, p := range panes {
			p.draw(region(p.at), false)
		}
		for y := range l.folders.size.Rows {
			all.Print(folderWidth, y, term.Span{Text: "│", Style: dim})
		}
		all.Print(folderWidth, l.reader.y-1, term.Span{Text: "├" + strings.Repeat("─", l.reader.size.Columns), Style: dim})
	}

	// The terminal keeps the images of the open message while other things, or
	// other parts of it, are on screen.
	for _, p := range m.open.page.images {
		screen.Hold(p.Image)
	}
	for _, band := range m.bands() {
		screen.Hold(band)
	}
	for _, p := range m.open.mark {
		screen.Hold(p.Image)
	}
	m.viewBar(all.Sub(0, size.Rows-1, term.Size{Columns: size.Columns, Rows: 1}), l.narrow)
	switch box := m.overlay.(type) {
	case helpOverlay:
		if m.only != nil {
			viewHelp(all, aloneHelp)
		} else {
			viewHelp(all, help)
		}
	case accountPicker:
		m.viewAccounts(all, box)
	case picker:
		viewPicker(all, box, m.choices(box), len(m.folders)-1)
	case searchBox:
		viewSearchBox(region(l.list), box)
	case outboxBox:
		m.viewOutbox(all, box)
	case reviewBox:
		if draft, ok := m.draftByID(box.id); ok {
			viewReview(region(l.reader), box, draft)
		}
	}
	return screen
}

// viewSetup says why there is no mail and what to do about it.
func (m Model) viewSetup(r term.Region) {
	r.Print(margin, 0, term.Span{Text: "rex-mail is not set up", Style: bold})
	width := r.Size().Columns - 2*margin
	y := 2
	for _, text := range []string{m.setup.File, m.setup.Problem, "", m.setup.Fix} {
		y = paragraph(r, margin, y, width, text, term.Style{})
	}
}

// paragraph wraps text into r from x, y and returns the row after it.
func paragraph(r term.Region, x, y, width int, text string, style term.Style) int {
	for _, line := range strings.Split(text, "\n") {
		for _, wrapped := range wrap(Line{{Text: line, Style: style}}, width) {
			r.Print(x, y, wrapped...)
			y++
		}
	}
	return y
}

// title draws a pane's first row. On a narrow screen it says what is behind.
func (m Model) title(r term.Region, p Pane, text string, narrow bool) {
	style := bold
	if m.focus == p {
		style = focused
	}
	if narrow && p != PaneFolders {
		text = "‹ " + text
	}
	r.Print(margin, 0, term.Span{Text: term.Truncate(text, r.Size().Columns-2*margin), Style: style})
}

// item draws the background and the marker of a list item on row y and returns
// the style for its text. The marker shows the selection without colours.
func (m Model) item(r term.Region, y int, p Pane, isSelected, unread bool) term.Style {
	style, marker := term.Style{}, " "
	switch {
	case isSelected && m.focus == p:
		style, marker = selected, "▸"
	case isSelected:
		style, marker = unfocused, "›"
	}
	style.Bold = unread
	r.Sub(0, y, term.Size{Columns: r.Size().Columns, Rows: 1}).Fill(style)
	r.Print(0, y, term.Span{Text: marker, Style: style})
	return style
}

func (m Model) viewFolders(r term.Region, narrow bool) {
	folders := m.shown().folders
	title := "Mail"
	if len(m.accounts.All) > 1 {
		title = m.accounts.Current
	}
	m.title(r, PaneFolders, title, narrow)
	width := r.Size().Columns
	if len(m.folders) == 0 {
		note := "No folders"
		switch m.foldersState.(type) {
		case loading:
			note = "Loading…"
		case failed:
			note = "Not loaded"
		}
		r.Print(2, titleRows, term.Span{Text: term.Truncate(note, width-3), Style: dim})
	}
	defer m.viewOutboxRow(r)
	for y, i := titleRows, m.folder.top; y < titleRows+m.height(PaneFolders) && y < r.Size().Rows && i < len(folders); y, i = y+1, i+1 {
		f := folders[i]
		style := m.item(r, y, PaneFolders, i == m.folder.selected, f.Unread > 0)
		count := ""
		if f.Unread > 0 {
			count = fmt.Sprint(f.Unread)
		}
		r.Print(2, y, term.Span{Text: term.Truncate(f.Name, width-4-len(count)), Style: style})
		r.Print(width-margin-len(count), y, term.Span{Text: count, Style: style})
	}
}

func (m Model) viewList(r term.Region, narrow bool) {
	width := r.Size().Columns
	c := m.shown()
	title := "Mail"
	if m.folder.selected < len(c.folders) {
		f := c.folders[m.folder.selected]
		title = f.Name
		if f.Unread > 0 {
			title += fmt.Sprintf(" · %d unread", f.Unread)
		}
	}
	search, searching := m.source.(Search)
	if searching {
		title = m.searchTitle(search)
	}
	// With nothing listed, the pane says how the folders or the messages are
	// coming along. With rows, the title does.
	state := m.listState
	if len(m.folders) == 0 {
		state = m.foldersState
	}
	if len(c.rows) > 0 && !searching {
		switch state.(type) {
		case loading:
			title += " · loading…"
		case failed:
			title += " · not up to date"
		}
	}
	heading := r
	status := watchStates[m.watch.state]
	if until := m.pausedUntil; !until.IsZero() {
		paused := "mark paused until " + until.Format("15:04")
		if status != "" {
			paused += " · " + status
		}
		status = paused
	}
	if status != "" {
		left := width - term.Width(status) - margin
		r.Print(left, 0, term.Span{Text: status, Style: dim})
		heading = r.Sub(0, 0, term.Size{Columns: left, Rows: 1})
	}
	m.title(heading, PaneList, title, narrow)

	if len(c.rows) == 0 {
		switch state := state.(type) {
		case loading:
			paragraph(r, 2, titleRows, width-2-margin, m.loadingNote(), dim)
		case failed:
			y := paragraph(r, 2, titleRows, r.Size().Columns-2-margin, state.reason, term.Style{})
			r.Print(2, y+1, term.Span{Text: "Press ctrl+r to try again.", Style: dim})
		default:
			none := "No messages"
			if searching {
				none = "No matches"
			}
			r.Print(2, titleRows, term.Span{Text: none, Style: dim})
		}
	}
	sender := max(min(width/5, 22), 12)
	for y, i := titleRows, m.message.top; y < r.Size().Rows && i < len(c.rows); y, i = y+1, i+1 {
		row := c.rows[i]
		style := m.item(r, y, PaneList, i == m.message.selected, row.Unread)
		if row.Unread {
			r.Print(1, y, term.Span{Text: "●", Style: style})
		}
		r.Print(3, y, term.Span{Text: term.Truncate(row.From, sender), Style: style})

		subject := row.Subject
		if row.HasAttachment {
			subject = "📎 " + subject
		}
		if row.Flagged {
			subject = "★ " + subject
		}
		if row.Answered {
			subject = "↩ " + subject
		}
		x := 3 + sender + 2
		date := width - margin - term.Width(row.Date)
		r.Print(x, y, term.Span{Text: term.Truncate(subject, date-x-2), Style: style})
		r.Print(date, y, term.Span{Text: row.Date, Style: style})
	}
}

// loadingNote stands where mail is to appear, and says what it waits for once
// that takes long.
func (m Model) loadingNote() string {
	if m.waiting == "" {
		return "Loading…"
	}
	return "Loading… Waiting for " + m.waiting + "."
}

func (m Model) viewReader(r term.Region, narrow bool) {
	width := r.Size().Columns - 2*margin
	if m.only != nil && m.open.row.ID == "" {
		m.viewAbsent(r)
		return
	}
	if m.open.row.ID == "" {
		r.Print(margin, titleRows, term.Span{Text: term.Truncate("Press enter on a message to read it.", width), Style: dim})
		return
	}
	head := m.readerTop()
	if head > 0 {
		m.title(r, PaneReader, m.open.row.Subject, narrow)
	}
	if state, ok := m.open.state.(failed); ok {
		y := paragraph(r, margin, head, width, state.reason, term.Style{})
		r.Print(margin, y+1, term.Span{Text: term.Truncate("Press ctrl+r to try again.", width), Style: dim})
		return
	}
	if len(m.open.page.lines) == 0 {
		paragraph(r, margin, head, width, m.loadingNote(), dim)
		return
	}
	top := m.top()
	below := r.Sub(0, head, term.Size{Columns: r.Size().Columns, Rows: r.Size().Rows - head})
	defer m.viewHints(below) // over all else
	if m.view() == modePicture {
		x, y := m.indent(), -top
		for _, band := range m.bands() {
			below.Image(x, y, band)
			y += band.Rows
		}
		if m.focus == PaneReader {
			for _, p := range m.open.mark {
				below.Image(x+p.Column, p.Line-top, p.Image)
			}
		}
		if what := m.drawing(); what != "" {
			m.viewBusy(below, what)
		}
		return
	}

	text := below.Sub(margin, 0, term.Size{Columns: width, Rows: below.Size().Rows})
	if m.view() == modeSource {
		for y := range text.Size().Rows {
			if i := top + y; i < len(m.open.source) {
				text.Print(0, y, m.open.source[i].Spans...)
			}
		}
		return
	}
	var cursor []area
	if l, ok := m.focusedLink(); ok && m.focus == PaneReader {
		cursor = l.areas
	}
	for y := range text.Size().Rows {
		if i := top + y; i < len(m.open.page.lines) {
			text.Print(0, y, highlighted(m.open.page.lines[i], i, cursor)...)
		}
	}
	for _, p := range m.open.page.images {
		text.Image(p.Column, p.Line-top, p.Image)
	}
	if what := m.drawing(); what != "" {
		m.viewBusy(below, what)
	} else if p, ok := m.open.picture.(unrendered); ok {
		banner(text, "No picture: "+p.reason)
	}
}

// banner writes a notice over the top of r.
func banner(r term.Region, text string) {
	width := r.Size().Columns
	for y, line := range wrap(Line{{Text: text, Style: bar}}, width) {
		r.Sub(0, y, term.Size{Columns: width, Rows: 1}).Fill(bar)
		r.Print(0, y, line...)
	}
}

// viewBar shows the keys that matter in the focused pane, where the focused
// link goes, or what went wrong.
func (m Model) viewBar(r term.Region, narrow bool) {
	width := r.Size().Columns - 2*margin
	var text string
	_, picking := m.overlay.(picker)
	_, typing := m.overlay.(searchBox)
	_, choosing := m.overlay.(accountPicker)
	review, reviewing := m.overlay.(reviewBox)
	_, listing := m.overlay.(outboxBox)
	labels, labelled := m.overlay.(hints)
	switch l, onLink := m.focusedLink(); {
	case m.note != "":
		text = strings.ReplaceAll(m.note, "\n", " ")
	case labelled && labels.copying:
		text = "type a label to copy  esc cancel"
	case labelled:
		text = "type a label to open  esc cancel"
	case choosing:
		text = "j/k choose  enter switch  esc cancel"
	case m.setup != nil && len(m.accounts.All) > 0:
		text = "ctrl+r reload  a account  ? help"
	case m.setup != nil && m.only != nil:
		text = "ctrl+r reload  q close  ? help"
	case m.setup != nil:
		text = "ctrl+r reload  ? help"
	case picking:
		text = "type to filter  ↑/↓ choose  enter move  esc cancel"
	case listing:
		text = "j/k choose  enter open  d discard  esc close"
	case reviewing:
		draft, _ := m.draftByID(review.id)
		text = reviewHints(draft)
	case typing:
		text = "enter search  esc cancel  ctrl+u clear  from: to: subject: is: has: since:"
	case m.only != nil && m.open.row.ID == "":
		text = "q close"
		if _, broken := m.open.state.(failed); broken {
			text = "ctrl+r reload  q close"
		}
	case m.focus == PaneFolders:
		text = "j/k folder  enter open  ctrl+r reload  ? help"
	case m.focus == PaneList:
		text = m.listHints(width, narrow)
	case onLink:
		const keys = "enter open  y copy"
		before := "→ "
		if l.misleading {
			before = "Not what it says: → "
			if width < 40 { // the address matters more
				before = "! → "
			}
		}
		text = before + destination(l.url, width-term.Width(before))
		if term.Width(text)+len("   "+keys) <= width {
			text += "   " + keys
		}
	default:
		if m.only != nil {
			marks := m.marks()
			text = marks + m.readerHints(width-term.Width(marks), narrow)
		} else {
			text = m.readerHints(width, narrow)
		}
	}
	// A send that can be taken back says so until it cannot.
	if o, ok := m.undoable(); ok && m.note == "" && m.overlay == nil && !m.warns() {
		text = fmt.Sprintf("Sending in %ds · z takes it back · to ", o.Wait)
		text += NameRecipients(o.recipients(), width-term.Width(text))
	}
	r.Fill(bar)
	r.Print(margin, 0, term.Span{Text: term.Truncate(text, width), Style: bar})
}

// listHints is the list's keys that fit in width.
func (m Model) listHints(width int, narrow bool) string {
	if narrow && m.source == nil {
		return fitted([]string{"enter read", "e archive", "d del", "q folders"}, width)
	}
	hints := []string{"j/k move", "enter read"}
	if m.source != nil {
		hints = []string{"q folder", "enter read"}
	}
	if row, ok := m.selected(); ok && !narrow && row.ID == m.open.row.ID {
		switch {
		case m.offersImages():
			hints = append(hints, "i images")
		case m.mode == modePicture && m.blocked():
			hints = append(hints, "v images")
		}
	}
	if len(m.accounts.All) > 1 {
		hints = append(hints, "a account")
	}
	if m.source != nil {
		return fitted(append(hints, "/ edit search", "e archive", "d delete"), width)
	}
	return fitted(append(hints, "/ search", "e archive", "d delete", "m move", "s flag", "u read"), width)
}

// offersImages is whether the message in the reader has remote images that
// have not been asked for.
func (m Model) offersImages() bool {
	return m.blocked() && m.mode == modeText && len(m.open.page.remote) > 0
}

// fitted is as many of hints as fit in width, the most useful first, and then
// the key for the rest.
func fitted(hints []string, width int) string {
	const help = "? help"
	text := ""
	for _, hint := range hints {
		if term.Width(text+hint+"  "+help) <= width {
			text += hint + "  "
		}
	}
	return text + help
}

// readerHints is the reader's keys that fit in width.
func (m Model) readerHints(width int, narrow bool) string {
	hints := []string{"j/k scroll"}
	if narrow {
		hints = []string{"q back"}
	}
	if m.only != nil {
		hints = []string{"q close", "r reply"}
	}
	if len(m.links()) > 0 {
		hints = append(hints, "tab link")
	}
	source := "S source"
	switch {
	case m.mode == modeSource:
		source = "S text"
	case m.open.mail == nil:
	case m.open.mail.HTML == "":
		hints = append(hints, "no picture")
	case m.mode == modePicture && m.blocked():
		hints = append(hints, "v images")
	case m.mode == modePicture:
		hints = append(hints, "v text")
	default:
		hints = append(hints, "v picture")
	}
	if m.offersImages() {
		hints = append(hints, "i images")
	}
	hints = append(hints, "e archive", "d delete", "m move", source)
	switch {
	case m.only != nil:
		hints = append(hints, "s flag", "u read")
	case !narrow:
		hints = append(hints, "q back", "s flag", "u read")
	}
	return fitted(hints, width)
}

const boxWidth = 44

// viewBox draws an empty box with a title in the middle of the screen, with
// lines rows inside its border.
func viewBox(screen term.Region, title string, lines int) term.Region {
	return viewBoxOf(screen, title, lines, boxWidth)
}

// viewBoxOf is viewBox with a width of its own.
func viewBoxOf(screen term.Region, title string, lines, width int) term.Region {
	size := screen.Size()
	box := screen.Sub((size.Columns-width)/2, (size.Rows-lines-2)/2, term.Size{Columns: width, Rows: lines + 2})
	box.Fill(term.Style{})
	edge := strings.Repeat("─", width-2)
	box.Print(0, 0, term.Span{Text: "┌" + edge + "┐"})
	box.Print(2, 0, term.Span{Text: " " + title + " ", Style: bold})
	for y := 1; y <= lines; y++ {
		box.Print(0, y, term.Span{Text: "│"})
		box.Print(width-1, y, term.Span{Text: "│"})
	}
	box.Print(0, lines+1, term.Span{Text: "└" + edge + "┘"})
	return box
}

type keyHelp struct{ keys, does string }

// help is every key and what it does. The README's table is made from it.
var help = []keyHelp{
	{"j k ↓ ↑  g G", "move, scroll, top, end"},
	{"ctrl+f/b d/u", "a page, half a page"},
	{"enter", "open"},
	{"h l ← →  tab", "change pane"},
	{"/", "search the folder"},
	{"tab  f", "next link, label links"},
	{"enter o  y", "open the link, copy it"},
	{"v  S  i", "picture, source, images"},
	{"q esc", "back"},
	{"u  s", "read or unread, flag or not"},
	{"e  d #", "archive, delete to Trash"},
	{"m", "move to a folder"},
	{"a  ] [", "accounts: pick, next, back"},
	{"t  f  A", "tab, float in list, agent"},
	{"c  r  R  F", "new, reply, all, forward"},
	{"O  z", "outbox, take back a send"},
	{"click  wheel", "select or open, scroll"},
	{"ctrl+r  ?", "reload, close this help"},
}

func viewHelp(screen term.Region, keys []keyHelp) {
	box := viewBox(screen, "Keys", len(keys))
	for i, line := range keys {
		box.Print(2, i+1, term.Span{Text: fmt.Sprintf("%-15s%s", line.keys, line.does)})
	}
}

// choice draws the background and the marker of a line to choose on row y of a
// box of width, and returns the line and the style for its text.
func choice(box term.Region, y, width int, isSelected bool) (term.Region, term.Style) {
	style, marker := term.Style{}, " "
	if isSelected {
		style, marker = selected, "▸"
	}
	row := box.Sub(1, y, term.Size{Columns: width - 2, Rows: 1})
	row.Fill(style)
	row.Print(0, 0, term.Span{Text: marker, Style: style})
	return row, style
}

// viewPicker draws the folders to choose from under what has been typed. The
// box has room for all of them, so that it stays put while typing narrows them.
func viewPicker(screen term.Region, p picker, choices []Folder, all int) {
	height := max(min(all, screen.Size().Rows-6), 1)
	box := viewBox(screen, "Move to", height+1)
	box.Print(2, 1, term.Span{Text: term.Truncate("> "+p.filter, boxWidth-4)})
	if len(choices) == 0 {
		box.Print(2, 2, term.Span{Text: "No folder matches", Style: dim})
		return
	}
	top := max(p.selected-height+1, 0)
	for y, i := 2, top; y < height+2 && i < len(choices); y, i = y+1, i+1 {
		row, style := choice(box, y, boxWidth, i == p.selected)
		row.Print(2, 0, term.Span{Text: term.Truncate(choices[i].Name, boxWidth-6), Style: style})
	}
}

// wrap breaks line into lines of at most width cells, between words where it
// can.
func wrap(line Line, width int) []Line {
	width = max(width, 2) // room for a wide grapheme
	var out []Line
	var current Line
	used := 0
	for _, span := range line {
		for _, word := range strings.SplitAfter(span.Text, " ") {
			length := term.Width(strings.TrimRight(word, " "))
			if used > 0 && used+length > width {
				out, current, used = append(out, current), nil, 0
			}
			if length > width {
				trimmed := strings.TrimRight(word, " ")
				rows := term.Rows(trimmed, width)
				for _, row := range rows[:len(rows)-1] {
					out = append(out, Line{{Text: row, Style: span.Style, Link: span.Link}})
				}
				word = rows[len(rows)-1] + word[len(trimmed):]
			}
			current = append(current, term.Span{Text: word, Style: span.Style, Link: span.Link})
			used += term.Width(word)
		}
	}
	return append(out, current)
}

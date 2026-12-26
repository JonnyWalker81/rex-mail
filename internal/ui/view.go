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

	titleRows  = 1 // above the items of a list pane
	headerRows = 3 // above a message's text: subject, sender, a blank line
	margin     = 1 // left and right of text
)

var (
	dim     = term.Style{Dim: true}
	bold    = term.Style{Bold: true}
	focused = term.Style{Bold: true, FG: term.Palette(6)}
	bar     = term.Style{Inverse: true}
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
	l := layoutFor(size)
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

	m.viewBar(all.Sub(0, size.Rows-1, term.Size{Columns: size.Columns, Rows: 1}), l.narrow)
	if m.help {
		viewHelp(all)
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
		for _, wrapped := range wrap(Body{{{Text: line, Style: style}}}, width) {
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
func (m Model) item(r term.Region, y int, p Pane, selected, unread bool) term.Style {
	style, marker := term.Style{Bold: unread}, " "
	switch {
	case selected && m.focus == p:
		style.Inverse, marker = true, "▸"
	case selected:
		style.BG, marker = term.Palette(8), "›"
	}
	r.Sub(0, y, term.Size{Columns: r.Size().Columns, Rows: 1}).Fill(style)
	r.Print(0, y, term.Span{Text: marker, Style: style})
	return style
}

func (m Model) viewFolders(r term.Region, narrow bool) {
	m.title(r, PaneFolders, "Mail", narrow)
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
	for y, i := titleRows, m.folder.top; y < r.Size().Rows && i < len(m.folders); y, i = y+1, i+1 {
		f := m.folders[i]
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
	title := "Mail"
	if m.folder.selected < len(m.folders) {
		f := m.folders[m.folder.selected]
		title = f.Name
		if f.Unread > 0 {
			title += fmt.Sprintf(" · %d unread", f.Unread)
		}
	}
	// With nothing listed, the pane says how the folders or the messages are
	// coming along. With rows, the title does.
	state := m.listState
	if len(m.folders) == 0 {
		state = m.foldersState
	}
	if len(m.rows) > 0 {
		switch state.(type) {
		case loading:
			title += " · loading…"
		case failed:
			title += " · not up to date"
		}
	}
	m.title(r, PaneList, title, narrow)

	if len(m.rows) == 0 {
		switch state := state.(type) {
		case loading:
			r.Print(2, titleRows, term.Span{Text: "Loading…", Style: dim})
		case failed:
			y := paragraph(r, 2, titleRows, r.Size().Columns-2-margin, state.reason, term.Style{})
			r.Print(2, y+1, term.Span{Text: "Press r to try again.", Style: dim})
		default:
			r.Print(2, titleRows, term.Span{Text: "No messages", Style: dim})
		}
	}
	width := r.Size().Columns
	sender := max(min(width/5, 22), 12)
	for y, i := titleRows, m.message.top; y < r.Size().Rows && i < len(m.rows); y, i = y+1, i+1 {
		row := m.rows[i]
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
		x := 3 + sender + 2
		date := width - margin - term.Width(row.Date)
		r.Print(x, y, term.Span{Text: term.Truncate(subject, date-x-2), Style: style})
		r.Print(date, y, term.Span{Text: row.Date, Style: style})
	}
}

func (m Model) viewReader(r term.Region, narrow bool) {
	width := r.Size().Columns - 2*margin
	if m.open.row.ID == "" {
		r.Print(margin, titleRows, term.Span{Text: term.Truncate("Press enter on a message to read it.", width), Style: dim})
		return
	}
	m.title(r, PaneReader, m.open.row.Subject, narrow)
	r.Print(margin, 1, term.Span{Text: term.Truncate(m.open.row.From+" · "+m.open.row.Date, width), Style: dim})
	switch state := m.open.state.(type) {
	case loading:
		r.Print(margin, headerRows, term.Span{Text: "Loading…", Style: dim})
		return
	case failed:
		y := paragraph(r, margin, headerRows, width, state.reason, term.Style{})
		r.Print(margin, y+1, term.Span{Text: term.Truncate("Press enter on the message to try again.", width), Style: dim})
		return
	}
	lines := wrap(m.open.body, width)
	text := r.Sub(margin, headerRows, term.Size{Columns: width, Rows: r.Size().Rows - headerRows})
	for y := range text.Size().Rows {
		if i := m.open.scroll + y; i < len(lines) {
			text.Print(0, y, lines[i]...)
		}
	}
}

// viewBar shows the keys that matter in the focused pane, or what went wrong.
func (m Model) viewBar(r term.Region, narrow bool) {
	hints := [...]string{
		PaneFolders: "j/k folder  enter messages  r reload  ? help",
		PaneList:    "j/k move  enter read  h folders  tab pane  r reload  ? help",
		PaneReader:  "j/k scroll  ctrl+d/u half page  q back  ? help",
	}
	text := hints[m.focus]
	if narrow && m.focus == PaneList {
		text = "j/k move  enter read  q folders  ? help"
	}
	if m.setup != nil {
		text = "r reload  ? help"
	}
	if m.error != "" {
		text = m.error
	}
	r.Fill(bar)
	r.Print(margin, 0, term.Span{Text: term.Truncate(text, r.Size().Columns-2*margin), Style: bar})
}

var help = []string{
	"j k ↓ ↑        move or scroll",
	"g G            top, bottom",
	"ctrl+d ctrl+u  half a page",
	"enter          open",
	"h l ← →        pane left, right",
	"tab shift+tab  next, previous pane",
	"q esc          back",
	"r              reload",
	"click          select, again to open",
	"wheel          scroll under the pointer",
	"?              close this help",
}

// viewHelp draws the keys in a box in the middle of the screen.
func viewHelp(screen term.Region) {
	const width = 44
	size := screen.Size()
	box := screen.Sub((size.Columns-width)/2, (size.Rows-len(help)-2)/2, term.Size{Columns: width, Rows: len(help) + 2})
	box.Fill(term.Style{})
	edge := strings.Repeat("─", width-2)
	box.Print(0, 0, term.Span{Text: "┌" + edge + "┐"})
	box.Print(2, 0, term.Span{Text: " Keys ", Style: bold})
	for i, line := range help {
		box.Print(0, i+1, term.Span{Text: "│"})
		box.Print(2, i+1, term.Span{Text: line})
		box.Print(width-1, i+1, term.Span{Text: "│"})
	}
	box.Print(0, len(help)+1, term.Span{Text: "└" + edge + "┘"})
}

// wrap breaks each line of body into lines of at most width cells, between
// words where it can.
func wrap(body Body, width int) []Line {
	width = max(width, 2) // room for a wide grapheme
	var out []Line
	for _, line := range body {
		var current Line
		used := 0
		for _, span := range line {
			for _, word := range strings.SplitAfter(span.Text, " ") {
				length := term.Width(strings.TrimRight(word, " "))
				if used > 0 && used+length > width {
					out, current, used = append(out, current), nil, 0
				}
				for ; length > width; length = term.Width(strings.TrimRight(word, " ")) {
					var head string
					head, word = term.Cut(word, width)
					out = append(out, Line{{Text: head, Style: span.Style, Link: span.Link}})
				}
				current = append(current, term.Span{Text: word, Style: span.Style, Link: span.Link})
				used += term.Width(word)
			}
		}
		out = append(out, current)
	}
	return out
}

package ui

import (
	"cmp"
	"image"
	"net/url"
	"slices"
	"strings"

	"rex-mail/internal/term"
)

// link is one link of a page or a picture, and the cells that it covers.
type link struct {
	url   string
	areas []area // from the top
	// misleading says that the words of the link name another address.
	misleading bool
}

// area is the columns from up to to of a line of a page or a picture.
type area struct{ line, from, to int }

// byPlace orders areas as they are read.
func byPlace(a, b area) int { return cmp.Or(a.line-b.line, a.from-b.from) }

// cellsOf is the cells that areas of a picture touch, a line at a time.
func cellsOf(areas []image.Rectangle, cell term.CellSize) []area {
	var out []area
	for _, a := range areas {
		for line := a.Min.Y / cell.Height; line*cell.Height < a.Max.Y; line++ {
			out = append(out, area{line, a.Min.X / cell.Width, (a.Max.X + cell.Width - 1) / cell.Width})
		}
	}
	slices.SortFunc(out, byPlace)
	return out
}

// linksOf finds the links in the text of a page from line start on, and in the
// images that are links. A link that wraps is one.
func linksOf(lines []Line, start int, images []link) []link {
	var links []link
	open := -1 // the link that the text so far ends in
	for i := start; i < len(lines); i++ {
		if len(lines[i]) == 0 {
			open = -1
		}
		column := 0
		for _, span := range lines[i] {
			width := term.Width(span.Text)
			switch at := (area{i, column, column + width}); {
			case span.Link == "":
				if strings.Trim(span.Text, " │") != "" {
					open = -1
				}
			case open >= 0 && links[open].url == span.Link:
				links[open].areas = append(links[open].areas, at)
			default:
				open = len(links)
				links = append(links, link{url: span.Link, areas: []area{at}})
			}
			column += width
		}
	}
	links = append(links, images...)
	slices.SortStableFunc(links, func(a, b link) int { return byPlace(a.areas[0], b.areas[0]) })
	return links
}

// links are the links that the reader shows. The source has none.
func (m Model) links() []link {
	switch m.view() {
	case modeText:
		return m.open.page.links
	case modePicture:
		var links []link
		for _, l := range m.drawn().links {
			// The text view knows more ways in which words can be hidden.
			misleading := l.Misleading || slices.ContainsFunc(m.open.page.links, func(t link) bool { return t.url == l.URL && t.misleading })
			links = append(links, link{url: l.URL, areas: cellsOf(l.Areas, shapeOf(m.open.picture).cell), misleading: misleading})
		}
		return links
	}
	return nil
}

// focusedLink is the link that the cursor is on.
func (m Model) focusedLink() (link, bool) {
	links, n := m.links(), m.open.link[m.view()]
	if n < 1 || n > len(links) {
		return link{}, false
	}
	return links[n-1], true
}

// selectLink puts the cursor of the view that is shown on link n.
func (m Model) selectLink(n int) Model {
	m.open.link[m.view()] = n
	if m.view() == modePicture {
		return m.markLink()
	}
	return m
}

// markLink makes what shows where the cursor is in the picture, which cannot be
// inverted as text is.
func (m Model) markLink() Model {
	m.open.mark = nil
	picture, n := m.drawn(), m.open.link[modePicture]
	if n < 1 || n > len(picture.links) {
		return m
	}
	m.open.mark = term.Mark(picture.bands, shapeOf(m.open.picture).cell, picture.links[n-1].Areas)
	for i := range m.open.mark {
		m.lastImage++
		m.open.mark[i].Image.ID = m.lastImage
	}
	return m
}

// stepLink moves the link cursor by step and scrolls its link into view. From
// a link that is off screen, or none, it starts at what is on screen.
func (m Model) stepLink(step int) Model {
	links := m.links()
	height := m.height(PaneReader)
	top := m.top()
	bottom := top + height
	visible := func(l link) bool {
		return slices.ContainsFunc(l.areas, func(a area) bool { return a.line >= top && a.line < bottom })
	}
	i := m.open.link[m.view()] - 1
	switch current, ok := m.focusedLink(); {
	case ok && visible(current):
		i = (i + step + len(links)) % len(links)
	case step > 0:
		i = max(slices.IndexFunc(links, func(l link) bool { return l.areas[0].line >= top }), 0)
	default:
		for i = len(links) - 1; i > 0 && links[i].areas[0].line >= bottom; i-- {
		}
	}
	m = m.selectLink(i + 1)
	first, last := links[i].areas[0].line, links[i].areas[len(links[i].areas)-1].line
	m.open.scroll[m.view()] = min(first, max(top, last-height+1))
	return m
}

// linkAt is the number, from 1, of the link at a column of a line.
func (m Model) linkAt(line, column int) int {
	if m.view() == modePicture {
		return m.pictureLinkAt(line, column)
	}
	return 1 + slices.IndexFunc(m.links(), func(l link) bool {
		return slices.ContainsFunc(l.areas, func(a area) bool { return a.line == line && column >= a.from && column < a.to })
	})
}

// pictureLinkAt is linkAt in a picture, where one cell can touch two links: it
// is the one with the most of the cell.
func (m Model) pictureLinkAt(line, column int) int {
	cell := shapeOf(m.open.picture).cell
	at := image.Rect(column*cell.Width, line*cell.Height, (column+1)*cell.Width, (line+1)*cell.Height)
	found, most := 0, 0
	for i, l := range m.drawn().links {
		covered := 0
		for _, a := range l.Areas {
			part := a.Intersect(at)
			covered += part.Dx() * part.Dy()
		}
		if covered > most {
			found, most = i+1, covered
		}
	}
	return found
}

// followLink selects link n and opens it, as a label or a click asks. One whose
// words name another address is only selected, and the bar says where it goes.
// A click in the text opens that too, for the address is written beside it.
func (m Model) followLink(n int, clicked bool) (Model, []Cmd) {
	m = m.selectLink(n)
	l, ok := m.focusedLink()
	if !ok || !l.misleading || clicked && m.view() == modeText {
		return m.openFocused()
	}
	const warning, then = "Not what it says: → ", "  enter opens"
	width := m.size.Columns - 2*margin
	m.note = warning + destination(l.url, width-term.Width(warning))
	if term.Width(m.note+then) <= width {
		m.note += then
	}
	return m, nil
}

// openFocused asks for the focused link to be opened.
func (m Model) openFocused() (Model, []Cmd) {
	l, ok := m.focusedLink()
	if !ok {
		return m, nil
	}
	m.note = "Opening " + l.url
	return m, []Cmd{OpenLink{URL: l.url}}
}

func (m Model) copyFocused() (Model, []Cmd) {
	l, ok := m.focusedLink()
	if !ok {
		return m.showHints(true)
	}
	m.note = "Copied " + l.url
	return m, []Cmd{Copy{Text: l.url}}
}

// highlighted is line with the spans that start in one of the areas of line y
// inverted.
func highlighted(line Line, y int, areas []area) Line {
	out := slices.Clone(line)
	column := 0
	for i, span := range out {
		if slices.ContainsFunc(areas, func(a area) bool { return a.line == y && column >= a.from && column < a.to }) {
			out[i].Style.Inverse = true
		}
		column += term.Width(span.Text)
	}
	return out
}

// destination is where a link goes, in at most width cells. The user name that
// an address can carry is left out, because it can pass for the host, and a
// shortened address keeps the end of its host.
func destination(raw string, width int) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return term.Truncate(raw, width)
	}
	u.User = nil
	if start := u.Scheme + "://" + u.Host; term.Width(start) < width {
		return term.Truncate(u.String(), width)
	}
	host := u.Host
	for term.Width(host) > width-1 && host != "" {
		host = host[1:]
	}
	return "…" + host
}

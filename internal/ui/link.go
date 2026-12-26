package ui

import (
	"cmp"
	"net/url"
	"slices"
	"strings"

	"rex-mail/internal/term"
)

// link is one link of a page, and the cells that it covers.
type link struct {
	url   string
	areas []area // from the top
}

// area is the columns from up to to of a line of a page.
type area struct{ line, from, to int }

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
	slices.SortStableFunc(links, func(a, b link) int {
		return cmp.Or(a.areas[0].line-b.areas[0].line, a.areas[0].from-b.areas[0].from)
	})
	return links
}

// links are the links that the reader shows, which only the text has.
func (m Model) links() []link {
	if m.view() != modeText {
		return nil
	}
	return m.open.page.links
}

// focusedLink is the link that the cursor is on.
func (m Model) focusedLink() (link, bool) {
	links := m.links()
	if m.open.link < 1 || m.open.link > len(links) {
		return link{}, false
	}
	return links[m.open.link-1], true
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
	i := m.open.link - 1
	switch current, ok := m.focusedLink(); {
	case ok && visible(current):
		i = (i + step + len(links)) % len(links)
	case step > 0:
		i = max(slices.IndexFunc(links, func(l link) bool { return l.areas[0].line >= top }), 0)
	default:
		for i = len(links) - 1; i > 0 && links[i].areas[0].line >= bottom; i-- {
		}
	}
	m.open.link = i + 1
	first, last := links[i].areas[0].line, links[i].areas[len(links[i].areas)-1].line
	m.open.scroll[modeText] = min(first, max(top, last-height+1))
	return m
}

// linkAt is the number, from 1, of the link at a column of a line.
func (m Model) linkAt(line, column int) int {
	return 1 + slices.IndexFunc(m.links(), func(l link) bool {
		return slices.ContainsFunc(l.areas, func(a area) bool { return a.line == line && column >= a.from && column < a.to })
	})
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
		m.note = "Press tab to choose a link to copy."
		return m, nil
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

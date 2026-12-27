package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

// Source is which messages of a folder the list holds. nil is all of them.
type Source interface{ source() }

// Search is the messages of a folder that match what the user typed.
type Search struct {
	Line  string // as typed
	Query mail.Query
}

func (Search) source() {}

// searchBox is the query field that takes the place of the list's title.
type searchBox struct {
	field   field
	problem string // why the line cannot be searched for
}

func (searchBox) overlay() {}

const searchLabel = "Search: "

// show lists source of the current folder.
func (m Model) show(source Source) (Model, []Cmd) {
	if source == nil && m.source == nil {
		return m, nil
	}
	m.source, m.focus = source, PaneList
	return m.load()
}

// startSearch opens the query field, with the search that is listed in it.
func (m Model) startSearch() Model {
	search, _ := m.source.(Search)
	m.focus, m.overlay = PaneList, searchBox{field: field{before: search.Line}}
	return m
}

func (m Model) typeQuery(box searchBox, k tea.KeyPressMsg) (Model, []Cmd) {
	switch k.Code {
	case tea.KeyEscape:
		m.overlay = nil
		return m, nil
	case tea.KeyEnter:
		line := strings.TrimSpace(box.field.text())
		if line == "" {
			m.overlay = nil
			return m.show(nil)
		}
		query, err := mail.ParseQuery(line)
		if err != nil {
			box.problem = err.Error()
			m.overlay = box
			return m, nil
		}
		m.overlay = nil
		return m.show(Search{Line: line, Query: query})
	}
	if next := box.field.key(k); next != box.field {
		box = searchBox{field: next}
	}
	m.overlay = box
	return m, nil
}

func (m Model) paste(text string) Model {
	if box, ok := m.overlay.(searchBox); ok {
		m.overlay = searchBox{field: box.field.insert(term.Clean(text, ' '))}
	}
	if box, ok := m.overlay.(reviewBox); ok && box.path != nil {
		next := box.path.insert(term.Clean(text, ' '))
		box.path = &next
		m.overlay = box
	}
	return m
}

// searchTitle is the list's title while it holds search results.
func (m Model) searchTitle(s Search) string {
	title := searchLabel + s.Line
	switch m.listState.(type) {
	case nil:
		total := m.shown().total
		if total == 1 {
			return title + " · 1 result"
		}
		return title + fmt.Sprintf(" · %d results", total)
	case loading:
		return title + " · searching…"
	}
	return title + " · failed"
}

// viewSearchBox draws the field over the first row of the list, and under it
// what is wrong with the line.
func viewSearchBox(r term.Region, box searchBox) {
	width := r.Size().Columns
	row := r.Sub(0, 0, term.Size{Columns: width, Rows: 1})
	row.Fill(term.Style{})
	row.Print(margin, 0, term.Span{Text: searchLabel, Style: focused})
	box.field.view(row.Sub(margin+len(searchLabel), 0, term.Size{Columns: width - 2*margin - len(searchLabel), Rows: 1}))
	if box.problem != "" {
		banner(r.Sub(0, titleRows, term.Size{Columns: width, Rows: r.Size().Rows - titleRows}), box.problem)
	}
}

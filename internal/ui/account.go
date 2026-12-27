package ui

import (
	"slices"

	"rex-mail/internal/term"
)

// Account is one that the block can show.
type Account struct{ Name, Email string }

// Accounts is the accounts that are set up, and the name of the one in use.
type Accounts struct {
	All     []Account
	Current string
}

// index is the place of the account in use among all, or -1.
func (a Accounts) index() int {
	return slices.IndexFunc(a.All, func(other Account) bool { return other.Name == a.Current })
}

// accountPicker is the box that asks which account to show.
type accountPicker struct{ selected int }

func (accountPicker) overlay() {}

// loadFolders asks for the folders of the account that the block is set to.
func (m Model) loadFolders() LoadFolders { return LoadFolders{Account: m.account, Switch: m.switches} }

// cleared is the screen with nothing of any account's mail on it.
func (m Model) cleared() Model {
	return Model{size: m.size, cell: m.cell, mode: m.mode, focus: PaneList,
		account: m.account, switches: m.switches, gen: m.gen, watch: m.watch, glance: m.glance, lastImage: m.lastImage}
}

// switchTo shows another account. Nothing of the one before stays, so that
// nothing can be done to it by mistake.
func (m Model) switchTo(name string) (Model, []Cmd) {
	if name == m.accounts.Current {
		m.overlay = nil
		return m, nil
	}
	next := m.cleared()
	next.account, next.switches = name, m.switches+1
	next.accounts = Accounts{m.accounts.All, name}
	next.foldersState = loading{}
	next.gen++
	return next, []Cmd{next.loadFolders()}
}

// changeAccount is the keys that pick an account, or step to the one beside the
// one in use.
func (m Model) changeAccount(key rune) (Model, []Cmd) {
	all, i := m.accounts.All, m.accounts.index()
	switch {
	case len(all) == 0: // not known yet
	case len(all) == 1 && i == 0:
		m.note = "There is only one account."
	case key == 'a':
		m.overlay = accountPicker{max(i, 0)}
	case key == ']':
		return m.switchTo(all[(i+1)%len(all)].Name)
	default:
		return m.switchTo(all[(max(i, 0)+len(all)-1)%len(all)].Name)
	}
	return m, nil
}

// accountRows is how many accounts the picker shows.
func (m Model) accountRows() int { return max(min(len(m.accounts.All), m.size.Rows-4), 1) }

func (m Model) pickAccount(p accountPicker, k term.Key) (Model, []Cmd) {
	last := len(m.accounts.All) - 1
	step, scrolled := scrollKey(k, m.accountRows())
	switch {
	case k.Code == term.KeyEscape || k.Rune == 'q':
		m.overlay = nil
		return m, nil
	case k.Code == term.KeyEnter:
		if p.selected > last {
			return m, nil
		}
		return m.switchTo(m.accounts.All[p.selected].Name)
	case scrolled:
	case k.Mods != 0:
	case k.Code == term.KeyDown || k.Rune == 'j':
		step = 1
	case k.Code == term.KeyUp || k.Rune == 'k':
		step = -1
	}
	p.selected = max(min(p.selected+step, last), 0)
	m.overlay = p
	return m, nil
}

// viewAccounts draws the accounts to choose from, with a mark on the one in use.
func (m Model) viewAccounts(screen term.Region, p accountPicker) {
	height := m.accountRows()
	box := viewBox(screen, "Account", height)
	name := 0
	for _, a := range m.accounts.All {
		name = max(name, term.Width(a.Name))
	}
	name = min(name, boxWidth/2)
	top := max(p.selected-height+1, 0)
	for y, i := 1, top; y <= height && i < len(m.accounts.All); y, i = y+1, i+1 {
		a := m.accounts.All[i]
		style, marker := term.Style{}, " "
		if i == p.selected {
			style.Inverse, marker = true, "▸"
		}
		row := box.Sub(1, y, term.Size{Columns: boxWidth - 2, Rows: 1})
		row.Fill(style)
		row.Print(0, 0, term.Span{Text: marker, Style: style})
		if a.Name == m.accounts.Current {
			row.Print(2, 0, term.Span{Text: "✓", Style: style})
		}
		row.Print(4, 0, term.Span{Text: term.Truncate(a.Name, name), Style: style})
		row.Print(4+name+2, 0, term.Span{Text: term.Truncate(a.Email, boxWidth-2-4-name-3), Style: style})
	}
}

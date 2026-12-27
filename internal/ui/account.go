package ui

import (
	"fmt"
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"rex-mail/internal/term"
)

// Account is one that the block can show.
type Account struct {
	Name, Email string
	// Unwatched says that its inbox is not watched, so that its unread mail is
	// known only while it is on screen.
	Unwatched bool
}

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
func (m Model) loadFolders() LoadFolders {
	return LoadFolders{Account: m.account, Switch: m.switches, Fallback: m.going != nil}
}

// cleared is the screen with nothing of any account's mail on it.
func (m Model) cleared() Model {
	focus, kept := PaneList, overlay(nil)
	if m.only != nil {
		focus = PaneReader
		// Its draft can be brought back in no other way there.
		if box, reviewing := m.overlay.(reviewBox); reviewing {
			kept = box
		}
	}
	return Model{size: m.size, cell: m.cell, mode: m.mode, focus: focus, only: m.only, overlay: kept, looks: m.looks,
		account: m.account, switches: m.switches, inboxes: m.inboxes, seen: m.seen, pausedUntil: m.pausedUntil, outbox: m.outbox,
		gen: m.gen, watch: m.watch, glance: m.glance, lastImage: m.lastImage}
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

func (m Model) pickAccount(p accountPicker, k tea.KeyPressMsg) (Model, []Cmd) {
	last := len(m.accounts.All) - 1
	step, scrolled := scrollKey(k, m.accountRows())
	switch {
	case k.Code == tea.KeyEscape || is(k, 'q'):
		m.overlay = nil
		return m, nil
	case k.Code == tea.KeyEnter:
		if p.selected > last {
			return m, nil
		}
		return m.switchTo(m.accounts.All[p.selected].Name)
	case scrolled:
	case k.Mod != 0:
	case k.Code == tea.KeyDown || k.Text == "j":
		step = 1
	case k.Code == tea.KeyUp || k.Text == "k":
		step = -1
	}
	p.selected = max(min(p.selected+step, last), 0)
	m.overlay = p
	return m, nil
}

// Inbox is how the inbox of one account stands.
type Inbox struct {
	Unread int
	// Arrivals counts the times that new mail has come.
	Arrivals uint64
}

// Inboxes is every inbox that is watched, by account.
type Inboxes struct {
	Accounts map[string]Inbox
	// PausedUntil is when new mail marks the tab again, or zero while it does.
	PausedUntil time.Time
}

func (Inboxes) msg() {}

// see notes how much has arrived in the account on screen. An account first
// heard of, or watched afresh, has nothing new.
func (m Model) see() Model {
	for name, inbox := range m.inboxes {
		seen, ok := m.seen[name]
		if ok && seen <= inbox.Arrivals && (name != m.accounts.Current || seen == inbox.Arrivals) {
			continue
		}
		m.seen = maps.Clone(m.seen)
		if m.seen == nil {
			m.seen = map[string]uint64{}
		}
		m.seen[name] = inbox.Arrivals
	}
	return m
}

// Unread is how many messages are unread in the inboxes of all accounts, and
// whether that is known of any.
func (m Model) Unread() (int, bool) {
	// The block's own count of the account on screen has its pending changes.
	total, known := m.InboxUnread()
	own := known
	for name, inbox := range m.inboxes {
		if name != m.accounts.Current || !own {
			total, known = total+inbox.Unread, true
		}
	}
	return total, known
}

// viewAccounts draws the accounts to choose from, with a mark on the one in
// use, each with its unread count and a dot if mail has arrived since it was
// last on screen.
func (m Model) viewAccounts(screen term.Region, p accountPicker) {
	height := m.accountRows()
	box := viewBox(screen, "Account", height)
	name := 0
	for _, a := range m.accounts.All {
		name = max(name, term.Width(a.Name))
	}
	name = min(name, boxWidth/2)
	const count = 6 // room for the dot and the number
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
		inbox := m.inboxes[a.Name]
		unread, known := inbox.Unread, !a.Unwatched
		if own, ok := m.InboxUnread(); ok && a.Name == m.accounts.Current {
			unread, known = own, true
		}
		text := ""
		switch {
		case !known:
			text = "not watched"
		case unread > 0:
			text = fmt.Sprint(unread)
		}
		right := boxWidth - 3 - len(text)
		row.Print(4+name+2, 0, term.Span{Text: term.Truncate(a.Email, boxWidth-2-4-name-3-max(count, len(text)+1)), Style: style})
		row.Print(right, 0, term.Span{Text: text, Style: style})
		if inbox.Arrivals > m.seen[a.Name] {
			row.Print(right-2, 0, term.Span{Text: "●", Style: style})
		}
	}
}

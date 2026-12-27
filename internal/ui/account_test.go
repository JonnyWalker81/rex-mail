package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

var two = Accounts{All: []Account{{Name: "home", Email: "ada@example.org"}, {Name: "work", Email: "ada@example.com"}}, Current: "home"}

// onTwo is the wide inbox of the first of two accounts.
func onTwo() Model {
	m, _ := apply(loaded(wide), FoldersLoaded{Folders: folders, Accounts: two})
	return m
}

func TestThePickerListsTheAccountsAndSwitches(t *testing.T) {
	m, cmds := apply(onTwo(), key('a'))
	expectCmds(t, cmds)
	expectScreenHas(t, m, "▸ ✓ home  ada@example.org")
	expectScreenHas(t, m, "    work  ada@example.com")

	closed, cmds := apply(m, named(tea.KeyEscape))
	expectCmds(t, cmds)
	if screen(closed) != screen(onTwo()) {
		t.Errorf("esc left\n%s", screen(closed))
	}

	// vim's scroll keys move in the picker too.
	down, _ := apply(m, ctrl('f'))
	expectScreenHas(t, down, "▸   work")
	up, _ := apply(down, ctrl('u'))
	expectScreenHas(t, up, "▸ ✓ home")

	m, cmds = apply(m, key('j'), named(tea.KeyEnter))
	expectCmds(t, cmds, LoadFolders{Account: "work", Switch: 1}, Watch{})
	expectLine(t, m, 0, "work")
	for _, old := range []string{"Ada Lovelace", "Inbox", "Archive"} {
		if strings.Contains(screen(m), old) {
			t.Errorf("%q of the account before is still shown\n%s", old, screen(m))
		}
	}
	// There is nothing to act on until the other account's mail arrives.
	_, cmds = apply(m, key('d'), key('s'), key('u'), named(tea.KeyEnter))
	expectCmds(t, cmds)
}

func TestAnswersOfTheAccountThatWasLeftAreDropped(t *testing.T) {
	m, _ := apply(onTwo(), key(']'))
	for _, late := range []Msg{
		FoldersLoaded{Folders: folders, Accounts: two},
		SetupNeeded{Problem: "late"},
		Failed{Cmd: LoadFolders{}, Text: "late", Accounts: two},
	} {
		next, cmds := apply(m, late)
		expectCmds(t, cmds)
		if screen(next) != screen(m) {
			t.Errorf("%T of before changed the screen\n%s", late, screen(next))
		}
	}
}

func TestSteppingThroughTheAccounts(t *testing.T) {
	for _, step := range []rune{']', '['} {
		_, cmds := apply(onTwo(), key(step))
		expectCmds(t, cmds, LoadFolders{Account: "work", Switch: 1}, Watch{})
	}

	alone, _ := apply(loaded(wide), FoldersLoaded{Folders: folders, Accounts: Accounts{two.All[:1], "home"}})
	for _, k := range []rune{'a', ']', '['} {
		m, cmds := apply(alone, key(k))
		expectCmds(t, cmds)
		expectLine(t, m, 15, "There is only one account.")
	}
}

func TestAnAccountThatFailsToLoadCanBeLeft(t *testing.T) {
	m, cmds := apply(onTwo(), key(']'))
	asked := cmds[0]
	m, again := apply(m, Failed{Cmd: asked, Text: "Sign-in failed.", Stale: true, Accounts: Accounts{two.All, "work"}})
	expectCmds(t, again) // no retry until the user asks
	expectScreenHas(t, m, "Sign-in failed.")
	_, cmds = apply(m, key('['))
	expectCmds(t, cmds, LoadFolders{Account: "home", Switch: 2})

	// r asks for the account switched to, not the block's own.
	_, cmds = apply(m, ctrl('r'))
	expectCmds(t, cmds, LoadFolders{Account: "work", Switch: 1})
}

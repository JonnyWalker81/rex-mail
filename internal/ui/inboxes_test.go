package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func inboxes(home, work Inbox) Inboxes {
	return Inboxes{Accounts: map[string]Inbox{"home": home, "work": work}}
}

func TestThePickerCountsAndMarksNewMail(t *testing.T) {
	// What had arrived before the block first heard of it is not new.
	m, _ := apply(onTwo(), inboxes(Inbox{Unread: 2}, Inbox{Unread: 7, Arrivals: 3}), key('a'))
	expectScreenHas(t, m, "7 │")
	if strings.Contains(screen(m), "● 7") {
		t.Errorf("old mail is marked new\n%s", screen(m))
	}

	m, _ = apply(m, inboxes(Inbox{Unread: 3, Arrivals: 1}, Inbox{Unread: 8, Arrivals: 4}))
	expectScreenHas(t, m, "● 8")
	// The account on screen is being looked at.
	if strings.Count(screen(m), "● 8") != 1 || strings.Contains(screen(m), "● 2") {
		t.Errorf("want only work marked\n%s", screen(m))
	}

	m, _ = apply(m, key('j'), named(tea.KeyEnter), FoldersLoaded{Folders: folders, Accounts: Accounts{two.All, "work"}, Request: LoadFolders{Account: "work", Switch: 1}}, key('a'))
	if strings.Contains(screen(m), "● 8") {
		t.Errorf("work is still marked new\n%s", screen(m))
	}
}

func TestUnreadIsOfEveryInbox(t *testing.T) {
	const own = 2
	m, _ := apply(onTwo(), FoldersLoaded{Folders: []Folder{{ID: "INBOX", Name: "Inbox", Unread: own, Role: RoleInbox}}, Accounts: two})
	// The block's count of its own account stands in for the watched one.
	m, _ = apply(m, inboxes(Inbox{Unread: 100}, Inbox{Unread: 7}))
	if total, ok := m.Unread(); !ok || total != own+7 {
		t.Errorf("Unread = %d, %v, want %d", total, ok, own+7)
	}
}

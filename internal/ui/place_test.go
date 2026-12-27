package ui

import (
	"testing"
)

var keyed = []Folder{{ID: "in", Key: "INBOX", Name: "Inbox", Unread: 3}}

// going asks a fresh screen to go to a message of the inbox, and returns the
// request for its first page.
func going(t *testing.T, uid uint32, chosen bool) (Model, LoadFolder) {
	t.Helper()
	m, _ := New()
	m, _ = apply(m, Resized{Size: wide}, Go{Place: Place{Account: "home", Folder: "INBOX", UIDValidity: 7, UID: uid, View: ViewReader}, Chosen: chosen})
	m, cmds := apply(m, FoldersLoaded{Folders: keyed, Accounts: two, Request: LoadFolders{Account: "home", Switch: 1, Fallback: true}})
	return m, cmds[0].(LoadFolder)
}

// uids is unread rows with the UIDs from high down to low.
func uids(high, low uint32) []Row {
	var rows []Row
	for uid := high; uid >= low; uid-- {
		rows = append(rows, Row{ID: MessageID(rune('A' + uid)), UIDValidity: 7, UID: uid, Subject: "s", Unread: true})
	}
	return rows
}

func readMarksIn(cmds []Cmd) []SetFlag {
	var out []SetFlag
	for _, c := range cmds {
		if flag, ok := c.(SetFlag); ok {
			out = append(out, flag)
		}
	}
	return out
}

func TestGoingToAMessageFurtherDownAsksForMoreOfTheFolder(t *testing.T) {
	m, first := going(t, 40, false)
	m, cmds := apply(m, FolderLoaded{Request: first, Rows: uids(100, 51), Total: 100})
	next := cmds[0].(LoadFolder)
	if next.Offset != 50 {
		t.Fatalf("asked %+v, want the page from 50", next)
	}
	if _, ok := m.Place(); ok {
		t.Error("a place on the way is kept")
	}
	m, cmds = apply(m, FolderLoaded{Request: next, Rows: uids(50, 1), Total: 100})
	if place, ok := m.Place(); !ok || place.UID != 40 || place.View != ViewReader {
		t.Errorf("at %+v", place)
	}
	if len(readMarksIn(cmds)) != 0 {
		t.Errorf("a restored message is marked read: %v", cmds)
	}
}

func TestGoingToAChosenMessageReadsIt(t *testing.T) {
	m, first := going(t, 98, true)
	_, cmds := apply(m, FolderLoaded{Request: first, Rows: uids(100, 51), Total: 100})
	if got := readMarksIn(cmds); len(got) != 1 || got[0].ID != MessageID(rune('A'+98)) || got[0].Flag != FlagRead {
		t.Errorf("marked %v, want message 98 read", got)
	}
}

func TestGoingStopsWhereTheMessageWouldBe(t *testing.T) {
	m, first := going(t, 60, true)
	rows := append(uids(100, 61), uids(59, 50)...)
	m, cmds := apply(m, FolderLoaded{Request: first, Rows: rows, Total: 100})
	for _, c := range cmds {
		if _, more := c.(LoadFolder); more {
			t.Errorf("asked for more: %v", c)
		}
	}
	if len(readMarksIn(cmds)) != 0 || m.open.row.ID != "" {
		t.Errorf("another message was taken for it: %v", cmds)
	}
}

func TestAKeyLeavesAPlaceOnTheWay(t *testing.T) {
	m, first := going(t, 98, true)
	m, _ = apply(m, key('j'))
	_, cmds := apply(m, FolderLoaded{Request: first, Rows: uids(100, 51), Total: 100})
	if len(readMarksIn(cmds)) != 0 {
		t.Errorf("the message gone to is marked after the user moved on: %v", cmds)
	}
}

func TestAMessagePopsOutFromTheListAndTheReader(t *testing.T) {
	m, first := going(t, 98, false)
	m, _ = apply(m, FolderLoaded{Request: first, Rows: uids(100, 51), Total: 100})
	at := Place{Account: "home", Folder: "INBOX", UIDValidity: 7, UID: 98, View: ViewReader}
	for k, float := range map[rune]bool{'t': false, 'f': true} {
		_, cmds := apply(m, key(k))
		expectCmds(t, cmds, PopOut{Place: at, Float: float})
	}
	list, _ := apply(m, key('h'), key('j'))
	at.UID = 97
	_, cmds := apply(list, PopOutCurrent{})
	expectCmds(t, cmds, PopOut{Place: at})
}

func TestAHandoffThatFailsSaysSo(t *testing.T) {
	m, cmds := apply(loaded(wide), key('A'))
	m, _ = apply(m, Failed{Cmd: cmds[0], Text: "Cannot reach the server."})
	expectScreenHas(t, m, "Could not hand it off. Cannot reach the server.")
	m, _ = apply(loaded(wide), FoldersLoaded{Folders: folders, Accounts: two})
	m, cmds = apply(m, key('c'))
	m, _ = apply(m, Failed{Cmd: cmds[0], Text: "Cannot reach the server."})
	expectScreenHas(t, m, "Could not start the draft. Cannot reach the server.")
}

// Messages above the one gone to may be expunged while it is being looked for.
func TestGoingStaysOnTheMessageWhenThoseAboveGo(t *testing.T) {
	m, first := going(t, 98, false)
	m, _ = apply(m, FolderLoaded{Request: first, Rows: uids(100, 99), Total: 100})
	m, cmds := apply(m, MailChanged{Folder: "in"})
	var again LoadFolder
	for _, c := range cmds {
		if load, ok := c.(LoadFolder); ok {
			again = load
		}
	}
	m, _ = apply(m, FolderLoaded{Request: again, Rows: uids(99, 50), Total: 99})
	if row, ok := m.selected(); !ok || row.UID != 98 {
		t.Errorf("the cursor is on %+v", row)
	}
}

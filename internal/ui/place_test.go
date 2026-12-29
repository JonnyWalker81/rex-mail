package ui

import (
	"slices"
	"testing"
)

var keyed = []Folder{{ID: "in", Key: "INBOX", Name: "Inbox", Unread: 3}}

// going asks a fresh screen to go to a message of the inbox, and returns the
// request for the list.
func going(t *testing.T, uid uint32, chosen bool) (Model, LoadFolder) {
	t.Helper()
	m, _ := New()
	m, _ = apply(m, Resized{Size: wide}, Go{Place: Place{Account: "home", Folder: "INBOX", UIDValidity: 7, UID: uid, View: ViewReader}, Chosen: chosen})
	m, cmds := apply(m, FoldersLoaded{Folders: keyed, Accounts: two, Request: LoadFolders{Account: "home", Switch: 1, Fallback: true}})
	at := ServerID{7, uid}
	if open, ok := cmds[0].(OpenPlace); !ok || open != (OpenPlace{Folder: "in", At: at}) {
		t.Fatalf("asked %+v first, want the message", cmds[0])
	}
	load := cmds[1].(LoadFolder)
	if load.Through != at {
		t.Fatalf("asked %+v, want the list down to the message", load)
	}
	return m, load
}

// readable is message uid as it is fetched.
func readable(uid uint32) MessageLoaded {
	row := uids(uid, uid)[0]
	return MessageLoaded{Folder: "in", ID: row.ID, Row: row, Mail: plainMail("Hello.")}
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

func TestAMessageGoneToIsReadBeforeTheListComes(t *testing.T) {
	m, first := going(t, 40, false)
	if _, ok := m.Place(); ok {
		t.Error("a place on the way is kept")
	}
	m, cmds := apply(m, readable(40))
	m = laidOut(m, cmds)
	expectScreenHas(t, m, "Hello.")
	m, after := apply(m, FolderLoaded{Request: first, Rows: uids(100, 40), Total: 100})
	if place, ok := m.Place(); !ok || place.UID != 40 || place.View != ViewReader {
		t.Errorf("at %+v", place)
	}
	if row, _ := m.selected(); row.UID != 40 {
		t.Errorf("message %d is selected in the list", row.UID)
	}
	if len(readMarksIn(append(cmds, after...))) != 0 {
		t.Errorf("a restored message is marked read: %v %v", cmds, after)
	}
}

func TestAPlaceReachedBeforeTheBlockHasASizeIsNotScrolledTo(t *testing.T) {
	sized, first := going(t, 98, false)
	m, _ := apply(sized, Resized{}, readable(98), FolderLoaded{Request: first, Rows: uids(100, 51), Total: 100}, Resized{Size: narrow}, key('q'))
	expectLine(t, m, 3, "▸") // below the two that are newer
}

func TestAChosenMessageIsReadOnceItIsThere(t *testing.T) {
	m, first := going(t, 40, true)
	m, cmds := apply(m, readable(40))
	if got := readMarksIn(cmds); len(got) != 1 || got[0].ID != readable(40).ID {
		t.Errorf("marked %v, want message 40 read", got)
	}
	_, cmds = apply(m, FolderLoaded{Request: first, Rows: uids(100, 40), Total: 100})
	if got := readMarksIn(cmds); len(got) != 0 {
		t.Errorf("the list marked %v", got)
	}
}

func TestAMessageTooFarDownToListCanBeTriaged(t *testing.T) {
	m, first := going(t, 40, true)
	m, _ = apply(m, readable(40), FolderLoaded{Request: first, Rows: uids(100, 51), Total: 100})
	id := readable(40).ID
	m, cmds := apply(m, key('u'))
	expectCmds(t, cmds, SetFlag{Folder: "in", ID: id, Flag: FlagRead, On: false})
	_, cmds = apply(m, key('u'))
	expectCmds(t, cmds, SetFlag{Folder: "in", ID: id, Flag: FlagRead, On: true})
}

func TestWhatIsKnownOfAFolderShowsUntilTheServerAnswers(t *testing.T) {
	m, first := going(t, 101, false)
	m, _ = apply(m, FolderLoaded{Request: first, Rows: uids(100, 51), Total: 100, Known: true})
	if len(m.rows) != 50 || m.listState == nil {
		t.Fatalf("%d rows, state %v", len(m.rows), m.listState)
	}
	// Newer than what was known.
	m, _ = apply(m, FolderLoaded{Request: first, Rows: uids(101, 51), Total: 101})
	if place, ok := m.Place(); !ok || place.UID != 101 || m.listState != nil {
		t.Errorf("at %+v, state %v", place, m.listState)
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
	_, popped := apply(m, key('t'))
	expectCmds(t, popped, PopOut{Place: at})
	// In the reader, f is for the links.
	_, popped = apply(m, key('h'), key('f'))
	expectCmds(t, popped, PopOut{Place: at, Float: true})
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

// Messages above the one gone to may be expunged while it is being looked for:
// the list that is known still has them, and the server's no longer.
func TestGoingStaysOnTheMessageWhenThoseAboveGo(t *testing.T) {
	for _, view := range []Showing{ViewList, ViewReader} {
		m, _ := New()
		m, _ = apply(m, Resized{Size: wide}, Go{Place: Place{Account: "home", Folder: "INBOX", UIDValidity: 7, UID: 98, View: view}})
		m, cmds := apply(m, FoldersLoaded{Folders: keyed, Accounts: two, Request: LoadFolders{Account: "home", Switch: 1, Fallback: true}})
		first := cmds[slices.IndexFunc(cmds, func(c Cmd) bool { _, ok := c.(LoadFolder); return ok })].(LoadFolder)
		m, _ = apply(m, FolderLoaded{Request: first, Rows: uids(100, 99), Total: 100, Known: true}, MailChanged{Folder: "in"})
		m, _ = apply(m, FolderLoaded{Request: first, Rows: uids(99, 50), Total: 99})
		if row, ok := m.selected(); !ok || row.UID != 98 {
			t.Errorf("%s: the cursor is on %+v", view, row)
		}
	}
}

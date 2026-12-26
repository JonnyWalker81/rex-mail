package ui

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"rex-mail/internal/term"
)

var (
	wide   = term.Size{Columns: 100, Rows: 16}
	narrow = term.Size{Columns: 50, Rows: 8}

	folders = []Folder{{ID: "in", Name: "Inbox", Unread: 2}, {ID: "ar", Name: "Archive"}}
	inbox   = []Row{
		{ID: "3", From: "Ada Lovelace", Subject: "Notes on the engine", Date: "Dec 24", Unread: true, Flagged: true, HasAttachment: true},
		{ID: "2", From: "Grace Hopper", Subject: "A very long subject line that cannot possibly fit into the space that the list has for it", Date: "Dec 23", Unread: true},
		{ID: "1", From: "漢字 テスト 長い名前の送信者", Subject: "Lunch 🍜", Date: "Dec 20"},
	}
	notes = Body{
		{{Text: "Hello,"}},
		{},
		{{Text: "The full notes have to wrap onto a second line of the reader. See "},
			{Text: "https://example.com/notes", Link: "https://example.com/notes"}, {Text: " for more."}},
	}
)

// apply feeds messages to m and returns the commands of the last one.
func apply(m Model, msgs ...Msg) (Model, []Cmd) {
	var cmds []Cmd
	for _, msg := range msgs {
		m, cmds = Update(m, msg)
	}
	return m, cmds
}

// loaded is the screen with the inbox listed.
func loaded(size term.Size) Model {
	m, _ := New()
	m, _ = apply(m, Resized{size}, FoldersLoaded{folders}, FolderLoaded{ID: "in", Rows: inbox})
	return m
}

func key(r rune) Msg             { return Input{term.Key{Rune: r}} }
func named(c term.KeyCode) Msg   { return Input{term.Key{Code: c}} }
func ctrl(r rune) Msg            { return Input{term.Key{Rune: r, Mods: term.ModCtrl}} }
func clickAt(x, y int) Msg       { return Input{term.Mouse{Kind: term.MousePress, X: x, Y: y}} }
func wheelAt(x, y, dy int) Msg   { return Input{term.Wheel{X: x, Y: y, DY: dy}} }
func screen(m Model) string      { return View(m, m.size).Text() }
func line(m Model, y int) string { return strings.Split(screen(m), "\n")[y] }

func expectScreen(t *testing.T, m Model, want string) {
	t.Helper()
	if got := screen(m); got != strings.TrimPrefix(want, "\n") {
		t.Errorf("screen is\n%s\nwant%s", got, want)
	}
}

func expectLine(t *testing.T, m Model, y int, want string) {
	t.Helper()
	if got := line(m, y); !strings.Contains(got, want) {
		t.Errorf("line %d is %q, want it to contain %q\n%s", y, got, want, screen(m))
	}
}

func expectCmds(t *testing.T, got []Cmd, want ...Cmd) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands %#v, want %#v", got, want)
	}
}

func TestStartingUp(t *testing.T) {
	m, cmds := New()
	expectCmds(t, cmds, LoadFolders{})
	m, _ = apply(m, Resized{narrow})
	expectLine(t, m, 1, "Loading…")

	m, cmds = apply(m, FoldersLoaded{folders})
	expectCmds(t, cmds, LoadFolder{ID: "in"})
	// Mail of a folder that is not on screen changes nothing.
	m, _ = apply(m, FolderLoaded{ID: "ar", Rows: inbox})
	expectLine(t, m, 1, "Loading…")

	m, _ = apply(m, FolderLoaded{ID: "in"})
	expectLine(t, m, 1, "No messages")
}

func TestWideScreen(t *testing.T) {
	m, cmds := apply(loaded(wide), named(term.KeyEnter))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "3"})
	m, _ = apply(m, MessageLoaded{Folder: "in", ID: "3", Body: notes})
	expectScreen(t, m, `
 Mail                 │ Inbox · 1 unread
› Inbox             1 │›  Ada Lovelace     ★ 📎 Notes on the engine                          Dec 24
  Archive             │ ● Grace Hopper     A very long subject line that cannot possibly f…  Dec 23
                      │   漢字 テスト 長…  Lunch 🍜                                          Dec 20
                      │
                      │
                      ├─────────────────────────────────────────────────────────────────────────────
                      │ Notes on the engine
                      │ Ada Lovelace · Dec 24
                      │
                      │ Hello,
                      │
                      │ The full notes have to wrap onto a second line of the reader. See
                      │ https://example.com/notes for more.
                      │
 j/k scroll  ctrl+d/u half page  q back  ? help
`)
}

func TestNarrowScreenShowsOnePaneAtATime(t *testing.T) {
	m := loaded(narrow)
	expectScreen(t, m, `
 ‹ Inbox · 2 unread
▸● Ada Lovelace  ★ 📎 Notes on the engine  Dec 24
 ● Grace Hopper  A very long subject lin…  Dec 23
   漢字 テスト…  Lunch 🍜                  Dec 20



 j/k move  enter read  q folders  ? help
`)
	m, _ = apply(m, key('j'), named(term.KeyEnter), MessageLoaded{Folder: "in", ID: "2", Body: notes})
	expectScreen(t, m, `
 ‹ A very long subject line that cannot possibly…
 Grace Hopper · Dec 23

 Hello,

 The full notes have to wrap onto a second line
 of the reader. See https://example.com/notes for
 j/k scroll  ctrl+d/u half page  q back  ? help
`)
	m, _ = apply(m, key('q'))
	expectLine(t, m, 2, "▸  Grace Hopper")
	m, _ = apply(m, named(term.KeyEscape))
	expectScreen(t, m, `
 Mail
▸ Inbox                                         1
  Archive




 j/k folder  enter messages  ? help
`)
}

func TestSelectionMovesAndStaysOnScreen(t *testing.T) {
	m := loaded(term.Size{Columns: 50, Rows: 4}) // two messages fit
	for _, step := range []struct {
		msg      Msg
		selected string
	}{
		{key('j'), "Grace"},
		{named(term.KeyDown), "漢字"},
		{key('j'), "漢字"},
		{key('k'), "Grace"},
		{key('g'), "Ada"},
		{named(term.KeyUp), "Ada"},
		{key('G'), "漢字"},
		{ctrl('u'), "Grace"},
		{ctrl('d'), "漢字"},
	} {
		m, _ = apply(m, step.msg)
		if !strings.Contains(screen(m), "▸● "+step.selected) && !strings.Contains(screen(m), "▸  "+step.selected) {
			t.Errorf("after %v, %s is not selected\n%s", step.msg, step.selected, screen(m))
		}
	}
}

func TestMovingBetweenPanes(t *testing.T) {
	focus := func(m Model) string { return line(m, m.size.Rows-1) }
	m := loaded(wide)
	list := focus(m)
	// Without a message there is nothing to read, so the reader is skipped.
	m, _ = apply(m, named(term.KeyTab))
	foldersBar := focus(m)
	if foldersBar == list {
		t.Fatal("tab from the list did not move to the folders")
	}
	m, _ = apply(m, key('l'), key('l'))
	if focus(m) != list {
		t.Errorf("right of the list: %q", focus(m))
	}

	m, _ = apply(m, named(term.KeyEnter))
	readerBar := focus(m)
	for _, step := range []struct {
		msg  Msg
		want string
	}{
		{key('h'), list},
		{key('h'), foldersBar},
		{key('h'), foldersBar},
		{named(term.KeyRight), list},
		{named(term.KeyTab), readerBar},
		{named(term.KeyTab), foldersBar},
		{Input{term.Key{Code: term.KeyTab, Mods: term.ModShift}}, readerBar},
		{key('q'), list},
		{named(term.KeyEnter), readerBar}, // the message that is open already
		{named(term.KeyEscape), list},
	} {
		m, _ = apply(m, step.msg)
		if focus(m) != step.want {
			t.Errorf("after %v: %q, want %q", step.msg, focus(m), step.want)
		}
	}
}

func TestChangingFolder(t *testing.T) {
	m, _ := apply(loaded(wide), named(term.KeyEnter), key('h'), key('h'))
	m, cmds := apply(m, key('j'))
	expectCmds(t, cmds, LoadFolder{ID: "ar"})
	expectLine(t, m, 1, "Loading…")
	expectLine(t, m, 8, "Press enter on a message to read it.")

	// The text of a message from the folder that was left is dropped, even
	// though the new folder could have one with the same ID.
	m, _ = apply(m, MessageLoaded{Folder: "in", ID: "3", Body: notes}, FolderLoaded{ID: "in", Rows: inbox})
	expectLine(t, m, 1, "Loading…")

	m, _ = apply(m, FolderLoaded{ID: "ar", Rows: []Row{{ID: "9", From: "Alan", Subject: "Old news"}}})
	expectLine(t, m, 1, "Old news")
}

func TestNewMailKeepsTheSelection(t *testing.T) {
	m, _ := apply(loaded(wide), key('j'))
	m, _ = apply(m, FolderLoaded{ID: "in", Rows: append([]Row{{ID: "4", From: "Newcomer", Unread: true}}, inbox...)})
	expectLine(t, m, 3, "▸● Grace Hopper")

	m, cmds := apply(m, FoldersLoaded{[]Folder{{ID: "new", Name: "Urgent"}, {ID: "in", Name: "Inbox", Unread: 3}}})
	expectCmds(t, cmds)
	expectLine(t, m, 2, "› Inbox             3")
}

func TestOpeningMarksAsReadWithoutChangingTheOldModel(t *testing.T) {
	before := loaded(narrow)
	unread := screen(before)
	after, _ := apply(before, named(term.KeyEnter), key('q'))
	expectLine(t, after, 0, "Inbox · 1 unread")
	expectLine(t, after, 1, "▸  Ada Lovelace")
	if screen(before) != unread {
		t.Errorf("Update changed the model it was given\n%s", screen(before))
	}
}

func TestScrollingAMessage(t *testing.T) {
	var long Body
	for i := range 30 {
		long = append(long, Line{{Text: "line " + strconv.Itoa(i)}})
	}
	// Rows 3 to 6 show the text.
	m, _ := apply(loaded(narrow), named(term.KeyEnter), MessageLoaded{Folder: "in", ID: "3", Body: long})
	for _, step := range []struct {
		msg   Msg
		first string
	}{
		{key('j'), "line 1"},
		{ctrl('d'), "line 3"},
		{ctrl('u'), "line 1"},
		{key('k'), "line 0"},
		{key('k'), "line 0"},
		{key('G'), "line 26"},
		{key('j'), "line 26"},
		{key('g'), "line 0"},
		{wheelAt(5, 5, 1), "line 3"},
		{wheelAt(5, 5, -1), "line 0"},
	} {
		m, _ = apply(m, step.msg)
		if got := strings.TrimSpace(line(m, 3)); got != step.first {
			t.Errorf("after %v the text starts at %q, want %q", step.msg, got, step.first)
		}
	}
}

func TestMouseSelectsAndThenOpens(t *testing.T) {
	m, cmds := apply(loaded(wide), clickAt(40, 2))
	expectCmds(t, cmds)
	expectLine(t, m, 2, "▸● Grace Hopper")
	m, cmds = apply(m, clickAt(40, 2))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"})

	// A click on a folder focuses the folders and lists it.
	m, cmds = apply(m, clickAt(3, 2))
	expectCmds(t, cmds, LoadFolder{ID: "ar"})
	expectLine(t, m, 2, "▸ Archive")
	m, _ = apply(m, FolderLoaded{ID: "ar", Rows: inbox}, clickAt(3, 2))
	expectLine(t, m, 2, "› Archive")
	expectLine(t, m, 1, "▸● Ada Lovelace")

	// On a narrow screen the title goes back.
	n, _ := apply(loaded(narrow), clickAt(2, 0))
	expectLine(t, n, 1, "▸ Inbox")
}

func TestWheelScrollsTheListUnderThePointer(t *testing.T) {
	var rows []Row
	for i := range 40 {
		rows = append(rows, Row{ID: MessageID("m" + strconv.Itoa(i)), From: "sender", Subject: "subject " + strconv.Itoa(i)})
	}
	m, _ := apply(loaded(wide), FolderLoaded{ID: "in", Rows: rows}, key('h'), wheelAt(40, 2, 1))
	expectLine(t, m, 1, "subject 3")
	// The wheel takes neither the focus nor the selection.
	expectLine(t, m, 1, "▸ Inbox")
	m, _ = apply(m, key('l'), key('j'))
	expectLine(t, m, 1, "▸  sender")
	expectLine(t, m, 1, "subject 1")
}

func TestFailuresAreShownUntilTheNextKey(t *testing.T) {
	m, _ := apply(loaded(wide), named(term.KeyEnter),
		Failed{Cmd: OpenMessage{Folder: "in", ID: "3"}, Text: "connection lost"})
	expectLine(t, m, 15, "connection lost")
	expectLine(t, m, 8, "Press enter on a message to read it.")
	m, cmds := apply(m, named(term.KeyEnter))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "3"})
	expectLine(t, m, 15, "q back")

	start, _ := New()
	start, _ = apply(start, Resized{wide}, Failed{Cmd: LoadFolders{}, Text: "no network"})
	expectLine(t, start, 1, "No messages")
}

func TestHelp(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 50, Rows: 12}), key('?'))
	expectLine(t, m, 0, "Keys")
	expectLine(t, m, 11, "└")
	// Keys do nothing to the mail behind the help.
	m, cmds := apply(m, key('j'), named(term.KeyEnter))
	expectCmds(t, cmds)
	m, _ = apply(m, key('q'))
	expectLine(t, m, 1, "▸● Ada Lovelace")
}

func TestPastedTextIsNotRunAsKeys(t *testing.T) {
	m := loaded(wide)
	after, cmds := apply(m, Input{term.Paste{Text: "jj\r?"}})
	expectCmds(t, cmds)
	if screen(after) != screen(m) {
		t.Errorf("a paste changed the screen\n%s", screen(after))
	}
}

func TestEverySizeDraws(t *testing.T) {
	long := Body{{{Text: strings.Repeat("漢", 50)}}}
	for _, columns := range []int{0, 1, 2, 5, 23, 99, 100, 101} {
		for _, rows := range []int{0, 1, 2, 3, 5, 9} {
			m, _ := apply(loaded(wide), named(term.KeyEnter), MessageLoaded{Folder: "in", ID: "3", Body: long},
				Resized{term.Size{Columns: columns, Rows: rows}})
			for _, msg := range []Msg{key('G'), key('h'), key('j'), key('h'), key('j'), key('?'), clickAt(0, 0), wheelAt(0, 0, 1)} {
				m, _ = apply(m, msg)
				View(m, m.size)
			}
		}
	}
}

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

// answer is what a folder that holds rows replies to a request for them.
func answer(request Cmd, rows []Row) Msg {
	return FolderLoaded{Request: request.(LoadFolder), Rows: rows, Total: len(rows)}
}

// loaded is the screen with the inbox listed.
func loaded(size term.Size) Model { return listing(size, inbox) }

// listing is the screen with rows in the inbox.
func listing(size term.Size, rows []Row) Model {
	m, _ := New()
	m, cmds := apply(m, Resized{size}, FoldersLoaded{folders})
	m, _ = apply(m, answer(cmds[0], rows))
	return m
}

// numbered is n messages, "subject 0" the newest.
func numbered(from, n int) []Row {
	var rows []Row
	for i := from; i < from+n; i++ {
		rows = append(rows, Row{ID: MessageID("m" + strconv.Itoa(i)), From: "sender", Subject: "subject " + strconv.Itoa(i)})
	}
	return rows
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
	m, _ = apply(m, Resized{wide})
	expectLine(t, m, 1, "Loading…")

	m, cmds = apply(m, FoldersLoaded{folders})
	expectCmds(t, cmds, LoadFolder{ID: "in", Limit: 50, Gen: 1})
	expectLine(t, m, 1, "Loading…")

	m, _ = apply(m, answer(cmds[0], nil))
	expectLine(t, m, 1, "› Inbox             2 │  No messages")
}

func TestFoldersThatFailToLoad(t *testing.T) {
	m, _ := New()
	m, _ = apply(m, Resized{narrow}, Failed{Cmd: LoadFolders{}, Text: "Sign-in failed: the server said no to the password."})
	expectScreen(t, m, `
 ‹ Mail
  Sign-in failed: the server said no to the
  password.

  Press r to try again.


 j/k move  enter read  q folders  ? help
`)
	m, cmds := apply(m, key('r'))
	expectCmds(t, cmds, LoadFolders{})
	expectLine(t, m, 1, "Loading…")
}

func TestSetupNeeded(t *testing.T) {
	m, _ := New()
	m, _ = apply(m, Resized{narrow}, SetupNeeded{File: "/home/ada/accounts.toml", Problem: "The file does not exist.", Fix: "Create it, then press r."})
	expectScreen(t, m, `
 rex-mail is not set up

 /home/ada/accounts.toml
 The file does not exist.

 Create it, then press r.

 r reload  ? help
`)
	// There is nothing to move around in.
	m, cmds := apply(m, key('j'), named(term.KeyEnter), clickAt(3, 2))
	expectCmds(t, cmds)

	m, cmds = apply(m, key('r'))
	expectCmds(t, cmds, LoadFolders{})
	m, cmds = apply(m, FoldersLoaded{folders})
	m, _ = apply(m, answer(cmds[0], inbox))
	expectLine(t, m, 1, "Ada Lovelace")
}

func TestAFolderThatFailsToLoad(t *testing.T) {
	m, _ := New()
	m, cmds := apply(m, Resized{wide}, FoldersLoaded{folders})
	m, _ = apply(m, Failed{Cmd: cmds[0], Text: "Cannot reach mail.example.org."})
	expectLine(t, m, 1, "Cannot reach mail.example.org.")
	expectLine(t, m, 3, "Press r to try again.")

	m, cmds = apply(m, key('r'))
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2})
	expectLine(t, m, 1, "Loading…")
}

func TestReloadKeepsWhatIsOnScreenUntilTheAnswer(t *testing.T) {
	m, cmds := apply(loaded(wide), key('j'), key('r'))
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2})
	expectLine(t, m, 0, "Inbox · 2 unread · loading…")
	expectLine(t, m, 2, "▸● Grace Hopper")

	failure, _ := apply(m, Failed{Cmd: cmds[1], Text: "connection lost"})
	expectLine(t, failure, 0, "not up to date")
	expectLine(t, failure, 2, "▸● Grace Hopper")
	expectLine(t, failure, 15, "connection lost")

	// Mail that has arrived does not move the selection to another message.
	m, _ = apply(m, answer(cmds[1], append([]Row{{ID: "4", From: "Newcomer", Unread: true}}, inbox...)))
	expectLine(t, m, 3, "▸● Grace Hopper")
}

func TestRepliesThatAreTooLateAreDropped(t *testing.T) {
	m, _ := apply(loaded(wide), key('h'))
	m, toArchive := apply(m, key('j'))
	expectCmds(t, toArchive, LoadFolder{ID: "ar", Limit: 50, Gen: 2})
	m, back := apply(m, key('k'))
	old := []Row{{ID: "9", From: "Stale", Subject: "of the first visit"}}

	// The archive was left, and the inbox of the first visit is older than the
	// request that is waiting.
	m, _ = apply(m,
		answer(toArchive[0], old),
		answer(LoadFolder{ID: "in", Limit: 50, Gen: 1}, old),
		Failed{Cmd: toArchive[0], Text: "too late to matter"})
	expectLine(t, m, 1, "Loading…")
	if strings.Contains(screen(m), "too late") {
		t.Errorf("an old failure is shown\n%s", screen(m))
	}
	m, _ = apply(m, answer(back[0], inbox))
	expectLine(t, m, 1, "Ada Lovelace")

	// A message of a folder that was left, too.
	m, _ = apply(m, key('l'), named(term.KeyEnter), key('h'), key('h'), key('j'),
		MessageLoaded{Folder: "in", ID: "3", Body: notes})
	expectLine(t, m, 8, "Press enter on a message to read it.")
}

func TestTheNextPageLoadsNearTheEnd(t *testing.T) {
	m, _ := New()
	m, cmds := apply(m, Resized{wide}, FoldersLoaded{folders})
	m, cmds = apply(m, FolderLoaded{Request: cmds[0].(LoadFolder), Rows: numbered(0, 50), Total: 80})
	expectCmds(t, cmds)

	// Nothing is asked for until the selection is ten messages from the end.
	for range 39 {
		m, cmds = apply(m, key('j'))
		expectCmds(t, cmds)
	}
	m, cmds = apply(m, key('j'))
	next := LoadFolder{ID: "in", Offset: 50, Limit: 50, Gen: 1}
	expectCmds(t, cmds, next)
	m, cmds = apply(m, key('G'))
	expectCmds(t, cmds)
	// It is asked for once, and the rows that are there stay usable.
	m, cmds = apply(m, key('k'), key('j'))
	expectCmds(t, cmds)
	expectLine(t, m, 0, "loading…")

	// Mail that arrived in between shifts the pages, so the second one repeats
	// the last message of the first.
	m, cmds = apply(m, FolderLoaded{Request: next, Rows: numbered(49, 31), Total: 81})
	expectCmds(t, cmds)
	m, cmds = apply(m, key('j'))
	expectLine(t, m, 5, "▸  sender           subject 50")
	expectLine(t, m, 4, "subject 49")
	expectLine(t, m, 3, "subject 48")

	// The newest message is not listed yet, and asking for a page past the
	// oldest one brings nothing new, which ends the asking.
	m, cmds = apply(m, key('G'))
	last := LoadFolder{ID: "in", Offset: 80, Limit: 50, Gen: 1}
	expectCmds(t, cmds, last)
	m, cmds = apply(m, FolderLoaded{Request: last, Rows: numbered(79, 1), Total: 81}, key('j'))
	expectCmds(t, cmds)
}

func TestWideScreen(t *testing.T) {
	m, cmds := apply(loaded(wide), named(term.KeyEnter))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "3"})
	m, _ = apply(m, MessageLoaded{Folder: "in", ID: "3", Body: notes})
	expectScreen(t, m, `
 Mail                 │ Inbox · 2 unread
› Inbox             2 │›● Ada Lovelace     ★ 📎 Notes on the engine                          Dec 24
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
	expectLine(t, m, 2, "▸● Grace Hopper")
	m, _ = apply(m, named(term.KeyEscape))
	expectScreen(t, m, `
 Mail
▸ Inbox                                         2
  Archive




 j/k folder  enter messages  r reload  ? help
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
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 2})
	expectLine(t, m, 1, "Loading…")
	expectLine(t, m, 8, "Press enter on a message to read it.")

	m, _ = apply(m, answer(cmds[0], []Row{{ID: "9", From: "Alan", Subject: "Old news"}}))
	expectLine(t, m, 1, "Old news")
}

func TestFoldersArrivingAgainKeepTheSelectedOne(t *testing.T) {
	m, cmds := apply(loaded(wide), FoldersLoaded{[]Folder{{ID: "new", Name: "Urgent"}, {ID: "in", Name: "Inbox", Unread: 3}}})
	expectCmds(t, cmds)
	expectLine(t, m, 2, "› Inbox             3")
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
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 2})
	expectLine(t, m, 2, "▸ Archive")
	m, _ = apply(m, answer(cmds[0], inbox), clickAt(3, 2))
	expectLine(t, m, 2, "› Archive")
	expectLine(t, m, 1, "▸● Ada Lovelace")

	// On a narrow screen the title goes back.
	n, _ := apply(loaded(narrow), clickAt(2, 0))
	expectLine(t, n, 1, "▸ Inbox")
}

func TestWheelScrollsTheListUnderThePointer(t *testing.T) {
	m, _ := apply(listing(wide, numbered(0, 40)), key('h'), wheelAt(40, 2, 1))
	expectLine(t, m, 1, "subject 3")
	// The wheel takes neither the focus nor the selection.
	expectLine(t, m, 1, "▸ Inbox")
	m, _ = apply(m, key('l'), key('j'))
	expectLine(t, m, 1, "▸  sender")
	expectLine(t, m, 1, "subject 1")
}

func TestAMessageThatFailsToLoad(t *testing.T) {
	m, _ := apply(loaded(wide), named(term.KeyEnter),
		Failed{Cmd: OpenMessage{Folder: "in", ID: "3"}, Text: "connection lost"})
	expectLine(t, m, 10, "connection lost")
	expectLine(t, m, 12, "Press enter on the message to try again.")
	m, cmds := apply(m, key('h'), named(term.KeyEnter))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "3"})
	expectLine(t, m, 10, "Loading…")
}

func TestAStaleFolderIsListedAgain(t *testing.T) {
	m, cmds := apply(loaded(wide), named(term.KeyEnter))
	m, cmds = apply(m, Failed{Cmd: cmds[0], Text: "The folder changed on the server.", Stale: true})
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2})
	expectLine(t, m, 1, "Loading…")
	expectLine(t, m, 15, "The folder changed on the server.")
}

func TestHelp(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 50, Rows: 20}), key('?'))
	if s := screen(m); !strings.Contains(s, "┌─ Keys ") || !strings.Contains(s, "└") {
		t.Errorf("no help box\n%s", s)
	}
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

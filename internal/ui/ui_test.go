package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/mail"
	"rex-mail/internal/render"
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
	notes = plainMail("Hello,\n\n" +
		"The full notes have to wrap onto a second line of the reader. See https://example.com/notes for more.")
)

// apply feeds messages to m and returns the commands of the last one.
func apply(m Model, msgs ...Msg) (Model, []Cmd) {
	var cmds []Cmd
	for _, msg := range msgs {
		m, cmds = Update(m, msg)
	}
	return m, cmds
}

func plainMail(text string) render.Mail { return render.Mail{Plain: text} }

// opened answers the request for message id of the inbox with mail, and lays it
// out.
func opened(m Model, id MessageID, mail render.Mail) Model {
	m, cmds := apply(m, MessageLoaded{Folder: "in", ID: id, Mail: mail})
	return laidOut(m, cmds)
}

// laidOut answers each LayOut in cmds.
func laidOut(m Model, cmds []Cmd) Model {
	for _, cmd := range cmds {
		if lay, ok := cmd.(LayOut); ok {
			m, _ = apply(m, LaidOut{lay, render.Text(context.Background(), lay.Mail, render.TextOptions{Width: lay.Width, Remote: lay.Remote}), render.Source(lay.Raw, lay.Width)})
		}
	}
	return m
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
	m, cmds := apply(m, Resized{Size: size}, FoldersLoaded{folders})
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

// expectCmds compares the commands but for the delays that follow a
// selection, which the preview tests look at.
func expectCmds(t *testing.T, got []Cmd, want ...Cmd) {
	t.Helper()
	got = slices.DeleteFunc(slices.Clone(got), func(c Cmd) bool { _, later := c.(After); return later })
	if len(got) == 0 {
		got = nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands %#v, want %#v", got, want)
	}
}

func TestStartingUp(t *testing.T) {
	m, cmds := New()
	expectCmds(t, cmds, LoadFolders{})
	m, _ = apply(m, Resized{Size: wide})
	expectLine(t, m, 1, "Loading…")

	m, cmds = apply(m, FoldersLoaded{folders})
	expectCmds(t, cmds, LoadFolder{ID: "in", Limit: 50, Gen: 1}, Watch{Folder: "in"})
	expectLine(t, m, 1, "Loading…")

	m, _ = apply(m, answer(cmds[0], nil))
	expectLine(t, m, 1, "› Inbox             2 │  No messages")
}

func TestFoldersThatFailToLoad(t *testing.T) {
	m, _ := New()
	m, _ = apply(m, Resized{Size: narrow}, Failed{Cmd: LoadFolders{}, Text: "Sign-in failed: the server said no to the password."})
	expectScreen(t, m, `
 ‹ Mail
  Sign-in failed: the server said no to the
  password.

  Press r to try again.


 enter read  e archive  d del  q folders  ? help
`)
	m, cmds := apply(m, key('r'))
	expectCmds(t, cmds, LoadFolders{})
	expectLine(t, m, 1, "Loading…")
}

func TestSetupNeeded(t *testing.T) {
	m, _ := New()
	m, _ = apply(m, Resized{Size: narrow}, SetupNeeded{File: "/home/ada/config.toml", Problem: "The file does not exist.", Fix: "Create it, then press r."})
	expectScreen(t, m, `
 rex-mail is not set up

 /home/ada/config.toml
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
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{folders})
	m, _ = apply(m, Failed{Cmd: cmds[0], Text: "Cannot reach mail.example.org."})
	expectLine(t, m, 1, "Cannot reach mail.example.org.")
	expectLine(t, m, 3, "Press r to try again.")

	m, cmds = apply(m, key('r'))
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2}, Watch{Folder: "in"})
	expectLine(t, m, 1, "Loading…")
}

func TestReloadKeepsWhatIsOnScreenUntilTheAnswer(t *testing.T) {
	m, cmds := apply(loaded(wide), key('j'), key('r'))
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2}, Watch{Folder: "in"})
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
	expectCmds(t, toArchive, LoadFolder{ID: "ar", Limit: 50, Gen: 2}, Watch{Folder: "ar"})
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
		MessageLoaded{Folder: "in", ID: "3", Mail: notes})
	expectLine(t, m, 8, "Press enter on a message to read it.")
}

func TestTheNextPageLoadsNearTheEnd(t *testing.T) {
	m, _ := New()
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{folders})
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
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "3"}, SetFlag{Folder: "in", ID: "3", Flag: FlagRead, On: true})
	m = opened(m, "3", notes)
	expectScreen(t, m, `
 Mail                 │ Inbox · 1 unread
› Inbox             1 │›  Ada Lovelace     ★ 📎 Notes on the engine                          Dec 24
  Archive             │ ● Grace Hopper     A very long subject line that cannot possibly f…  Dec 23
                      │   漢字 テスト 長…  Lunch 🍜                                          Dec 20
                      │
                      │
                      ├─────────────────────────────────────────────────────────────────────────────
                      │ Notes on the engine
                      │ Date:    Dec 24
                      │ ───────────────────────────────────────────────────────────────────────────
                      │ Hello,
                      │
                      │ The full notes have to wrap onto a second line of the reader. See https://
                      │ example.com/notes for more.
                      │
 j/k scroll  tab link  no picture  e archive  d delete  m move  S source  q back  s flag  ? help
`)
}

func TestNarrowScreenShowsOnePaneAtATime(t *testing.T) {
	m := loaded(narrow)
	expectScreen(t, m, `
 ‹ Inbox · 2 unread
▸● Ada Lovelace  ★ 📎 Notes on the engine  Dec 24
 ● Grace Hopper  A very long subject lin…  Dec 23
   漢字 テスト…  Lunch 🍜                  Dec 20



 enter read  e archive  d del  q folders  ? help
`)
	m, _ = apply(m, key('j'), named(term.KeyEnter))
	m = opened(m, "2", notes)
	expectScreen(t, m, `
 ‹ A very long subject line that cannot possibly…
 Date:    Dec 23
 ────────────────────────────────────────────────
 Hello,

 The full notes have to wrap onto a second line
 of the reader. See https://example.com/notes for
 q back  tab link  no picture  e archive  ? help
`)
	m, _ = apply(m, key('q'))
	expectLine(t, m, 2, "▸  Grace Hopper")
	m, _ = apply(m, named(term.KeyEscape))
	expectScreen(t, m, `
 Mail
▸ Inbox                                         1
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
	m, _ = apply(m, named(term.KeyTab), named(term.KeyTab))
	foldersBar := focus(m)
	if foldersBar == list {
		t.Fatal("tab from the list did not move to the folders")
	}
	m, _ = apply(m, key('l'))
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
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 2}, Watch{Folder: "ar"})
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
	var long []string
	for i := range 30 {
		long = append(long, "line "+strconv.Itoa(i))
	}
	// Rows 1 to 6 show the message, under two lines of header.
	m, _ := apply(loaded(narrow), named(term.KeyEnter))
	m = opened(m, "3", plainMail(strings.Join(long, "\n")))
	for _, step := range []struct {
		msg   Msg
		first string
	}{
		{ctrl('d'), "line 1"},
		{key('j'), "line 2"},
		{ctrl('u'), strings.Repeat("─", 48)},
		{key('k'), "Date:    Dec 24"},
		{key('k'), "Date:    Dec 24"},
		{key('G'), "line 24"},
		{key('j'), "line 24"},
		{key('g'), "Date:    Dec 24"},
		{wheelAt(5, 5, 1), "line 1"},
		{wheelAt(5, 5, -1), "Date:    Dec 24"},
	} {
		m, _ = apply(m, step.msg)
		if got := strings.TrimSpace(line(m, 1)); got != step.first {
			t.Errorf("after %v the text starts at %q, want %q", step.msg, got, step.first)
		}
	}
}

func TestTheReaderShowsTheWholeMessage(t *testing.T) {
	message := render.Mail{
		Subject: "Trip report",
		From:    []mail.Address{{Name: "Ada", Email: "ada@example.org"}},
		To:      []mail.Address{{Email: "dev@example.org"}},
		Cc:      []mail.Address{{Name: "Grace", Email: "grace@example.org"}},
		Date:    time.Date(2026, 3, 4, 17, 5, 0, 0, time.Local),
		HTML:    "<h1>Arrived</h1><p>All <b>well</b>.</p>",
		Notices: []string{"the message is cut off or damaged"},
		Attachments: []render.Attachment{
			{Name: "map.pdf", Size: 2048},
		},
	}
	m, _ := apply(loaded(term.Size{Columns: 50, Rows: 20}), named(term.KeyEnter))
	m = opened(m, "3", message)
	expectScreen(t, m, `
 ‹ Notes on the engine
 From:    Ada <ada@example.org>
 To:      dev@example.org
 Cc:      Grace <grace@example.org>
 Date:    Wed, 4 Mar 2026 17:05
 Subject: Trip report
 ! the message is cut off or damaged
 ────────────────────────────────────────────────
 Arrived

 All well.

 Attachments:
   map.pdf  2.0 KB





 q back  v picture  e archive  d delete  ? help
`)
	for y, x := range map[int]int{8: 1, 10: 5} {
		if cell := View(m, m.size).Cell(x, y); !cell.Style.Bold {
			t.Errorf("%q at %d,%d is not bold", cell.Grapheme, x, y)
		}
	}
}

func TestAResizeLaysTheMessageOutAgain(t *testing.T) {
	words := plainMail(strings.Repeat("word ", 40))
	m, _ := apply(loaded(narrow), named(term.KeyEnter))
	m, first := apply(m, MessageLoaded{Folder: "in", ID: "3", Mail: words})
	expectLine(t, m, 1, "Loading…")
	m, second := apply(m, Resized{Size: term.Size{Columns: 30, Rows: 8}})
	if len(second) != 1 || second[0].(LayOut).Width != 28 {
		t.Fatalf("commands after a resize are %v", second)
	}
	// The layout for the width that has gone comes too late.
	m = laidOut(m, first)
	expectLine(t, m, 1, "Loading…")
	m = laidOut(m, second)
	expectLine(t, m, 3, "word word word word word")
	if strings.Contains(line(m, 3), "word word word word word word") {
		t.Errorf("the text is not wrapped to 28 cells\n%s", screen(m))
	}
}

func TestMouseSelectsAndThenOpens(t *testing.T) {
	m, cmds := apply(loaded(wide), clickAt(40, 2))
	expectCmds(t, cmds)
	expectLine(t, m, 2, "▸● Grace Hopper")
	m, cmds = apply(m, clickAt(40, 2))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"}, SetFlag{Folder: "in", ID: "2", Flag: FlagRead, On: true})

	// A click on a folder focuses the folders and lists it.
	m, cmds = apply(m, clickAt(3, 2))
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 2}, Watch{Folder: "ar"})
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
	expectLine(t, m, 8, "connection lost")
	expectLine(t, m, 10, "Press enter on the message to try again.")
	m, cmds := apply(m, key('h'), named(term.KeyEnter))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "3"})
	expectLine(t, m, 8, "Loading…")
}

func TestAStaleFolderIsListedAgain(t *testing.T) {
	m, cmds := apply(loaded(wide), named(term.KeyEnter))
	m, cmds = apply(m, Failed{Cmd: cmds[0], Text: "The folder changed on the server.", Stale: true})
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2})
	expectLine(t, m, 1, "Loading…")
	expectLine(t, m, 15, "The folder changed on the server.")
}

// filing is folders that triage keys have somewhere to move to.
var filing = []Folder{
	{ID: "in", Name: "Inbox", Unread: 2},
	{ID: "ar", Name: "Archive", Role: RoleArchive},
	{ID: "tr", Name: "Trash", Role: RoleTrash},
	{ID: "pr", Name: "Projects", Unread: 1},
}

// filed is a wide screen with the inbox of filing listed.
func filed() Model {
	m, _ := apply(loaded(wide), FoldersLoaded{filing})
	return m
}

// above is the screen without the key bar, where a failure is told.
func above(m Model) string {
	s := screen(m)
	return s[:strings.LastIndex(strings.TrimSuffix(s, "\n"), "\n")]
}

func TestTriageKeys(t *testing.T) {
	ada := func(flag Flag, on bool) Cmd { return SetFlag{Folder: "in", ID: "3", Flag: flag, On: on} }
	moved := func(dest FolderID) Cmd { return Move{Folder: "in", ID: "3", Dest: dest, Unread: true} }
	for name, tt := range map[string]struct {
		keys []Msg
		cmd  Cmd
		want map[int]string // lines of the screen afterwards
	}{
		"read": {[]Msg{key('u')}, ada(FlagRead, true), map[int]string{
			0: "Inbox · 1 unread", 1: "▸  Ada Lovelace     ★ 📎 Notes"}},
		"unflag": {[]Msg{key('s')}, ada(FlagStar, false), map[int]string{
			1: "▸● Ada Lovelace     📎 Notes"}},
		"archive": {[]Msg{key('e')}, moved("ar"), map[int]string{
			0: "Inbox · 1 unread", 1: "▸● Grace Hopper", 2: "Archive           1", 3: "Trash               │"}},
		"delete": {[]Msg{key('d')}, moved("tr"), map[int]string{
			1: "▸● Grace Hopper", 3: "Trash             1"}},
		"delete with #": {[]Msg{key('#')}, moved("tr"), map[int]string{
			1: "▸● Grace Hopper", 3: "Trash             1"}},
		"move": {[]Msg{key('m'), key('P'), key('r'), key('o'), named(term.KeyEnter)}, moved("pr"), map[int]string{
			1: "▸● Grace Hopper", 4: "Projects          2"}},
	} {
		t.Run(name, func(t *testing.T) {
			before := filed()
			m, cmds := apply(before, tt.keys...)
			expectCmds(t, cmds, tt.cmd)
			for y, want := range tt.want {
				expectLine(t, m, y, want)
			}

			done, _ := apply(m, Changed{Cmd: tt.cmd})
			if above(done) != above(m) {
				t.Errorf("once done the screen is\n%s\nwant\n%s", screen(done), screen(m))
			}

			undone, cmds := apply(m, Failed{Cmd: tt.cmd, Text: "connection lost.\n(reset)"})
			expectCmds(t, cmds)
			expectLine(t, undone, 15, "connection lost. (reset)")
			expectLine(t, undone, 15, "Could not")
			// The message is back, and the selection has stayed where it was.
			restored := before
			if !strings.Contains(line(m, 1), "Ada") {
				restored, _ = apply(before, key('j'))
			}
			if above(undone) != above(restored) {
				t.Errorf("after the failure the screen is\n%s\nwant\n%s", screen(undone), screen(restored))
			}
		})
	}
}

func TestChangesThatFailOneAfterAnother(t *testing.T) {
	// The server never made either, so neither may stick.
	before := filed()
	m, first := apply(before, key('s'))
	m, second := apply(m, key('s'))
	expectCmds(t, second, SetFlag{Folder: "in", ID: "3", Flag: FlagStar, On: true})
	m, _ = apply(m, Failed{Cmd: first[0]}, Failed{Cmd: second[0]})
	if above(m) != above(before) {
		t.Errorf("screen is\n%s", screen(m))
	}

	m, first = apply(before, key('u'))
	m, second = apply(m, key('u'))
	m, _ = apply(m, Failed{Cmd: first[0]}, Changed{Cmd: second[0]})
	if above(m) != above(before) {
		t.Errorf("unread again, the screen is\n%s", screen(m))
	}
}

func TestAPendingChangeHoldsAgainstAnOlderListing(t *testing.T) {
	m, cmds := apply(filed(), key('r'))
	listing := cmds[1]
	m, moves := apply(m, key('e'))
	// This was listed before the server moved the message.
	m, _ = apply(m, answer(listing, inbox), FoldersLoaded{filing})
	expectLine(t, m, 1, "▸● Grace Hopper")
	expectLine(t, m, 2, "Archive           1")
	m, _ = apply(m, Changed{Cmd: moves[0]})
	expectLine(t, m, 1, "▸● Grace Hopper")
}

func TestAChangeThatFailsAfterTheFolderWasLeft(t *testing.T) {
	m, moves := apply(filed(), key('e'))
	m, cmds := apply(m, key('h'), key('j'))
	m, _ = apply(m, answer(cmds[0], nil))
	expectLine(t, m, 2, "Archive           1")
	m, _ = apply(m, Failed{Cmd: moves[0], Text: "connection lost"})
	expectLine(t, m, 1, "Inbox             2")
	expectLine(t, m, 1, "No messages")
}

func TestAChangeToAStaleFolderListsItAgain(t *testing.T) {
	m, moves := apply(filed(), key('e'))
	m, cmds := apply(m, Failed{Cmd: moves[0], Text: "The folder changed on the server.", Stale: true})
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2})
	expectLine(t, m, 1, "Inbox             2 │  Loading…")
	expectLine(t, m, 2, "Archive             │")
}

func TestTheSelectionAfterTheOldestMessageIsGone(t *testing.T) {
	m, _ := apply(filed(), key('G'), key('e'))
	expectLine(t, m, 2, "▸● Grace Hopper")
	m, _ = apply(m, key('e'), key('e'))
	expectLine(t, m, 1, "No messages")
	m, cmds := apply(m, key('e'), key('s'), key('u'), key('d'), key('m'))
	expectCmds(t, cmds)
	expectLine(t, m, 15, "j/k move")
}

func TestTriageOfTheMessageBeingRead(t *testing.T) {
	m, _ := apply(filed(), named(term.KeyEnter), MessageLoaded{Folder: "in", ID: "3", Mail: notes})
	// Back in the reader, the keys act on what is read.
	m, cmds := apply(m, key('h'), key('l'), key('l'), key('s'))
	expectCmds(t, cmds, SetFlag{Folder: "in", ID: "3", Flag: FlagStar, On: false})

	m, cmds = apply(m, key('e'))
	expectCmds(t, cmds, Move{Folder: "in", ID: "3", Dest: "ar"})
	expectLine(t, m, 1, "▸● Grace Hopper")
	expectLine(t, m, 8, "Press enter on a message to read it.")

	// From the folder pane, nothing is done to the message out of sight.
	m, cmds = apply(m, key('h'), key('d'))
	expectCmds(t, cmds)
}

func TestNowhereToMoveTo(t *testing.T) {
	bare, cmds := apply(loaded(wide), key('e'))
	expectCmds(t, cmds)
	expectLine(t, bare, 15, "This account has no archive folder.")
	bare, cmds = apply(bare, key('d'))
	expectCmds(t, cmds)
	expectLine(t, bare, 15, "no Trash folder, so nothing was deleted.")
	expectLine(t, bare, 1, "Ada Lovelace")

	for _, tt := range []struct {
		role Role
		key  rune
		want string
	}{
		{RoleTrash, 'd', "Already in Trash."},
		{RoleArchive, 'e', "Already in the archive."},
		{RoleAll, 'e', "Already in the archive."},
	} {
		m, cmds := apply(loaded(wide), FoldersLoaded{[]Folder{{ID: "in", Name: "Here", Role: tt.role}}}, key(tt.key))
		expectCmds(t, cmds)
		expectLine(t, m, 15, tt.want)
	}
}

func TestArchivingIntoAllMail(t *testing.T) {
	// Gmail's All Mail holds the message already, so its count stays.
	m, _ := apply(loaded(wide), FoldersLoaded{[]Folder{{ID: "in", Name: "Inbox", Unread: 2}, {ID: "all", Name: "All Mail", Unread: 7, Role: RoleAll}}})
	m, cmds := apply(m, key('e'))
	expectCmds(t, cmds, Move{Folder: "in", ID: "3", Dest: "all", Unread: true})
	expectLine(t, m, 1, "Inbox             1")
	expectLine(t, m, 2, "All Mail          7")
}

func TestTheMovePicker(t *testing.T) {
	m, cmds := apply(filed(), key('m'))
	expectCmds(t, cmds)
	for y, want := range []string{"┌─ Move to ─", "│ >", "│▸ Archive", "│  Trash", "│  Projects", "└─"} {
		expectLine(t, m, 5+y, want)
	}
	expectLine(t, m, 15, "enter move  esc cancel")

	// Typing narrows the folders, also with letters that are keys elsewhere.
	m, cmds = apply(m, key('j'), key('e'))
	expectCmds(t, cmds)
	expectLine(t, m, 7, "▸ Projects")
	m, _ = apply(m, key('x'))
	expectLine(t, m, 7, "No folder matches")
	m, cmds = apply(m, named(term.KeyEnter), named(term.KeyBackspace), named(term.KeyBackspace), named(term.KeyBackspace),
		named(term.KeyDown), named(term.KeyDown), named(term.KeyDown), named(term.KeyUp), named(term.KeyEnter))
	expectCmds(t, cmds, Move{Folder: "in", ID: "3", Dest: "tr", Unread: true})

	m, cmds = apply(filed(), key('m'), named(term.KeyEscape))
	expectCmds(t, cmds)
	if screen(m) != screen(filed()) {
		t.Errorf("esc left\n%s", screen(m))
	}
}

func TestTheNextPageAfterAMove(t *testing.T) {
	m, _ := New()
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{filing})
	m, _ = apply(m, FolderLoaded{Request: cmds[0].(LoadFolder), Rows: numbered(0, 50), Total: 80})
	for range 39 {
		m, _ = apply(m, key('j'))
	}
	// One message fewer is listed, and will be on the server.
	m, cmds = apply(m, key('e'))
	expectCmds(t, cmds, Move{Folder: "in", ID: "m39", Dest: "ar"}, LoadFolder{ID: "in", Offset: 49, Limit: 50, Gen: 1})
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

// pictured is a message with an image of 4 by 3 cells between two words.
var pictured = render.Mail{
	HTML:   `<p>before</p><p><img src="cid:a" width="32" height="48"></p><p>after</p><p>1</p><p>2</p><p>3</p><p>4</p>`,
	Inline: map[string][]byte{"a": onePixelTaller()},
}

func onePixelTaller() []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 3))); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// imageRows is the screen rows that show cells of an image.
func imageRows(m Model) []int {
	s := View(m, m.size)
	var rows []int
	for y := range m.size.Rows {
		for x := range m.size.Columns {
			if strings.HasPrefix(s.Cell(x, y).Grapheme, "\U0010EEEE") {
				rows = append(rows, y)
				break
			}
		}
	}
	return rows
}

func TestAnImageScrollsWithTheText(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 50, Rows: 8}), named(term.KeyEnter))
	m = opened(m, "3", pictured)
	for _, step := range []struct {
		keys []Msg
		rows []int
	}{
		{nil, []int{5, 6}}, // under the header and "before"
		{[]Msg{key('j'), key('j')}, []int{3, 4, 5}},
		{[]Msg{key('j'), key('j'), key('j')}, []int{1, 2}},
		{[]Msg{key('G')}, nil},
	} {
		m, _ = apply(m, step.keys...)
		if got := imageRows(m); !slices.Equal(got, step.rows) {
			t.Errorf("after %v the image is on rows %v, want %v\n%s", step.keys, got, step.rows, screen(m))
		}
	}
}

func TestATerminalThatRefusesAnImageIsSaidSo(t *testing.T) {
	m, _ := apply(loaded(wide), Input{term.GraphicsReply{Reply: "i=1;OK"}})
	expectLine(t, m, 15, "j/k move")
	m, _ = apply(m, Input{term.GraphicsReply{Reply: "i=2;ENOSPC:no room"}})
	expectLine(t, m, 15, "could not show an image")
}

// linked is a message whose links are on lines of their own, the third one
// further down than the reader is high, and the last one long.
var linked = render.Mail{HTML: `<p>Start <a href="https://one.example.org/">one</a> and
	<a href="https://evil.example.net/login">https://bank.example.org</a></p>` +
	strings.Repeat("<p>filler</p>", 12) +
	`<p><a href="https://bank.example.org@long.evil.example.net/` + strings.Repeat("path/", 20) + `">three</a></p>`}

// reversed is the text of the cells drawn inverted, above the key bar.
func reversed(m Model) string {
	s := View(m, m.size)
	var out strings.Builder
	for y := range m.size.Rows - 1 {
		for x := range m.size.Columns {
			if cell := s.Cell(x, y); cell.Style.Inverse {
				out.WriteString(cell.Grapheme)
			}
		}
	}
	return out.String()
}

func TestTheLinkCursor(t *testing.T) {
	size := term.Size{Columns: 60, Rows: 10}
	tab, back := named(term.KeyTab), Input{term.Key{Code: term.KeyTab, Mods: term.ModShift}}
	m, _ := apply(loaded(size), named(term.KeyEnter))
	m = opened(m, "3", linked)
	for _, step := range []struct {
		msg          Msg
		cursor, goes string
	}{
		{tab, "one", "→ https://one.example.org/"},
		// The words name the bank; the line under them says where they go.
		{tab, "https://bank.example.org (→ https://evil.example.net/login)", "→ https://evil.example.net/login"},
		{tab, "three", "→ https://long.evil.example.net/path/"},
		{tab, "one", "→ https://one.example.org/"},
		{back, "three", "→ https://long.evil.example.net/path/"},
		{back, "https://bank.example.org (→ https://evil.example.net/login)", "→ https://evil.example.net/login"},
	} {
		m, _ = apply(m, step.msg)
		// A link that wraps is inverted on both of its lines.
		if got := strings.ReplaceAll(reversed(m), " ", ""); got != strings.ReplaceAll(step.cursor, " ", "") {
			t.Fatalf("the cursor is on %q, want %q\n%s", got, step.cursor, screen(m))
		}
		expectLine(t, m, 9, step.goes)
	}

	m, cmds := apply(m, named(term.KeyEnter))
	expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
	expectLine(t, m, 9, "Opening https://evil.example.net/login")
	_, cmds = apply(m, key('o'))
	expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
	_, cmds = apply(m, key('y'))
	expectCmds(t, cmds, Copy{Text: "https://evil.example.net/login"})

	m, _ = apply(m, Opened{URL: "https://evil.example.net/login", Err: errors.New("no app client is connected")})
	expectLine(t, m, 9, "Could not open the link: no app client is connected")
}

func TestALinkedImageCanBeFocusedAndClicked(t *testing.T) {
	m, _ := apply(loaded(wide), named(term.KeyEnter))
	m = opened(m, "3", render.Mail{HTML: `<a href="https://example.org/photos"><img src="cid:a" width="32" height="48"></a>`, Inline: pictured.Inline})
	focused, _ := apply(m, named(term.KeyTab))
	expectLine(t, focused, 15, "→ https://example.org/photos")
	_, cmds := apply(m, clickAt(23+1+3, 12))
	expectCmds(t, cmds, OpenLink{URL: "https://example.org/photos"})
}

func TestAClickOnALinkOpensIt(t *testing.T) {
	m, _ := apply(loaded(wide), named(term.KeyEnter))
	m = opened(m, "3", plainMail("See https://example.org/a today."))
	// The text starts under two lines of header; the link is its fifth cell on.
	m, cmds := apply(m, key('h'), clickAt(23+1+4, 10))
	expectCmds(t, cmds, OpenLink{URL: "https://example.org/a"})
	expectLine(t, m, 10, "See https://example.org/a today.")
	_, cmds = apply(m, clickAt(23+1+1, 10))
	expectCmds(t, cmds)
}

func TestTabChangesPaneWithoutLinks(t *testing.T) {
	m, _ := apply(loaded(wide), named(term.KeyEnter))
	m = opened(m, "3", plainMail("Nothing to follow."))
	m, cmds := apply(m, named(term.KeyTab), key('j'))
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 2}, Watch{Folder: "ar"})
}

func TestAShortenedAddressKeepsItsHost(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 30, Rows: 10}), named(term.KeyEnter))
	m = opened(m, "3", plainMail("https://bank.example.org.a-very-long-name.evil.example.net/login"))
	m, _ = apply(m, named(term.KeyTab))
	expectLine(t, m, 9, "….a-very-long-name.evil.example.net"[len("….a-very-long-name."):])
}

// designed is a message with both a text and HTML to draw.
var designed = render.Mail{HTML: `<h1>Heading</h1><p>Read <a href="https://example.org/">this</a>.</p>`}

var rawDesigned = []byte("Subject: Designed\r\nContent-Type: text/html\r\n\r\n" + designed.HTML)

// reading is a narrow screen with designed open, and the commands of its
// loading.
func reading(t *testing.T) (Model, []Cmd) {
	t.Helper()
	m, _ := apply(loaded(term.Size{Columns: 60, Rows: 12}), named(term.KeyEnter))
	m, cmds := apply(m, MessageLoaded{Folder: "in", ID: "3", Mail: designed, Raw: rawDesigned})
	return laidOut(m, cmds), cmds
}

// rasterOf is the one Rasterize in cmds.
func rasterOf(t *testing.T, cmds []Cmd) Rasterize {
	t.Helper()
	if len(cmds) != 1 {
		t.Fatalf("commands are %#v, want one Rasterize", cmds)
	}
	raster, ok := cmds[0].(Rasterize)
	if !ok {
		t.Fatalf("command is %#v, want a Rasterize", cmds[0])
	}
	return raster
}

// bands is a picture of the rows, each image 20 cells wide.
func bands(rows ...int) []term.Image {
	var out []term.Image
	for _, r := range rows {
		out = append(out, term.Image{PNG: []byte("png"), Columns: 20, Rows: r})
	}
	return out
}

// shownBands is the image ID and image row of the first cell of each screen row
// that shows an image.
func shownBands(m Model) []string {
	s := View(m, m.size)
	var out []string
	for y := range m.size.Rows {
		for x := range m.size.Columns {
			cell := s.Cell(x, y)
			if marks := []rune(cell.Grapheme); len(marks) == 3 && marks[0] == 0x10EEEE {
				for id := uint8(1); id < 20; id++ {
					if cell.Style.FG == term.RGB(0, 0, id) {
						out = append(out, fmt.Sprintf("%d:%d", id, slices.Index([]rune{0x305, 0x30D, 0x30E, 0x310}, marks[1])))
					}
				}
				break
			}
		}
	}
	return out
}

func TestThePictureOfAMessage(t *testing.T) {
	m, _ := reading(t)
	expectLine(t, m, 11, "v picture")
	m, cmds := apply(m, key('v'))
	raster := rasterOf(t, cmds)
	// 60 columns of 8 pixels, at the size of the terminal's text.
	if raster.Width != 480 || raster.Scale != 1 || raster.Mail.HTML != designed.HTML {
		t.Errorf("asked for %v pixels at %v", raster.Width, raster.Scale)
	}
	expectLine(t, m, 1, "Rendering the picture…")
	expectLine(t, m, 5, "Read this.")

	m, cmds = apply(m, Rasterized{Request: raster, Bands: bands(4, 4, 4)})
	expectCmds(t, cmds)
	// Ten rows: two bands of four and half of the third.
	if got, want := shownBands(m), []string{"1:0", "1:1", "1:2", "1:3", "2:0", "2:1", "2:2", "2:3", "3:0", "3:1"}; !slices.Equal(got, want) {
		t.Errorf("shown rows are %v, want %v\n%s", got, want, screen(m))
	}
	expectLine(t, m, 11, "v text")
	m, _ = apply(m, key('G'))
	if got := shownBands(m); got[0] != "1:2" || got[len(got)-1] != "3:3" {
		t.Errorf("at the bottom the rows are %v", got)
	}

	// The text is as it was left, and the picture is not drawn again.
	m, cmds = apply(m, key('v'))
	expectCmds(t, cmds)
	expectLine(t, m, 1, "Date:")
	if got := shownBands(m); got != nil {
		t.Errorf("the text shows the picture: %v", got)
	}
	m, cmds = apply(m, key('v'))
	expectCmds(t, cmds)
	if got := shownBands(m); got[0] != "1:2" {
		t.Errorf("the picture is back at %v", got)
	}

	// Another width needs another picture.
	m, cmds = apply(m, Resized{Size: term.Size{Columns: 40, Rows: 12}, Cell: term.CellSize{Width: 16, Height: 32}})
	var again []Cmd
	for _, cmd := range cmds {
		if r, ok := cmd.(Rasterize); ok {
			again = append(again, r)
		}
	}
	if r := rasterOf(t, again); r.Width != 320 || r.Scale != 2 {
		t.Errorf("asked for %v pixels at %v", r.Width, r.Scale)
	}
	expectLine(t, m, 1, "Rendering the picture…")
	// The picture that was asked for before comes too late.
	m, _ = apply(m, Rasterized{Request: raster, Bands: bands(4)})
	expectLine(t, m, 1, "Rendering the picture…")
}

func TestThePictureIsChosenForEveryMessage(t *testing.T) {
	m, _ := reading(t)
	m, _ = apply(m, key('v'), key('h'), key('j'), named(term.KeyEnter))
	_, cmds := apply(m, MessageLoaded{Folder: "in", ID: "2", Mail: designed})
	if len(cmds) != 2 || cmds[1].(Rasterize).ID != "2" {
		t.Errorf("commands for the next message are %#v", cmds)
	}
	// One without HTML shows its text, and says why. The choice stays.
	plain := opened(m, "2", plainMail("Just words."))
	expectLine(t, plain, 3, "Just words.")
	expectLine(t, plain, 11, "no picture")
	plain, cmds = apply(plain, key('v'))
	expectCmds(t, cmds)
	expectLine(t, plain, 11, "This message has no HTML, so there is no picture of it.")
	_, cmds = apply(plain, key('h'), key('j'), named(term.KeyEnter), MessageLoaded{Folder: "in", ID: "1", Mail: designed})
	if len(cmds) != 2 || cmds[1].(Rasterize).ID != "1" {
		t.Errorf("commands for a message with HTML are %#v", cmds)
	}
}

func TestAPictureThatFails(t *testing.T) {
	m, _ := reading(t)
	m, cmds := apply(m, key('v'))
	m, _ = apply(m, Rasterized{Request: rasterOf(t, cmds), Err: errors.New("no Chromium-family browser found. Install one.")})
	expectLine(t, m, 1, "No picture: no Chromium-family browser found.")
	expectLine(t, m, 5, "Read this.")
	expectLine(t, m, 11, "v picture")
	// The next key takes the notice away and leaves the text whole.
	dismissed, cmds := apply(m, key('k'))
	expectCmds(t, cmds)
	expectLine(t, dismissed, 1, "Date:")
	m, cmds = apply(m, key('v'))
	rasterOf(t, cmds) // tried again
	expectLine(t, m, 1, "Rendering the picture…")
}

func TestTheSourceOfAMessage(t *testing.T) {
	m, _ := reading(t)
	m, cmds := apply(m, key('S'))
	expectCmds(t, cmds)
	expectLine(t, m, 1, "Subject: Designed")
	expectLine(t, m, 2, "Content-Type: text/html")
	expectLine(t, m, 4, "<h1>Heading</h1>")
	expectLine(t, m, 11, "S text")
	// Links are of the text, so tab changes pane.
	m, _ = apply(m, named(term.KeyTab))
	expectLine(t, m, 11, "j/k folder")
	m, _ = apply(m, key('l'), key('l'), key('S'))
	expectLine(t, m, 1, "Date:")
}

func TestRemoteImagesLoadWhenAskedFor(t *testing.T) {
	message := render.Mail{HTML: `<p><img src="https://img.example.org/logo.png" alt="Logo"></p><p>text</p>`}
	m, _ := apply(loaded(term.Size{Columns: 60, Rows: 12}), named(term.KeyEnter))
	m = opened(m, "3", message)
	expectLine(t, m, 3, "[image: Logo]")
	expectLine(t, m, 11, "i images")
	if rows := imageRows(m); rows != nil {
		t.Errorf("an image is shown unasked, on rows %v", rows)
	}

	m, cmds := apply(m, key('i'))
	want := FetchImages{Folder: "in", ID: "3", URLs: []string{"https://img.example.org/logo.png"}}
	expectCmds(t, cmds, want)
	expectLine(t, m, 11, "Loading remote images…")
	_, again := apply(m, key('i'))
	expectCmds(t, again)

	m, cmds = apply(m, ImagesFetched{Request: want, Images: map[string][]byte{want.URLs[0]: onePixelTaller()}})
	m = laidOut(m, cmds)
	if rows := imageRows(m); rows == nil {
		t.Errorf("the image is not shown\n%s", screen(m))
	}
	if s := screen(m); strings.Contains(s, "[image: Logo]") || strings.Contains(s, "i images") {
		t.Errorf("the placeholder or the offer is still there\n%s", s)
	}

	// The picture loads them too.
	_, cmds = apply(m, key('v'))
	if !rasterOf(t, cmds).Remote {
		t.Error("the picture is drawn without them")
	}
}

func TestAPictureIsDrawnAgainWithRemoteImages(t *testing.T) {
	message := render.Mail{HTML: `<img src="https://img.example.org/logo.png" alt="Logo">`}
	m, _ := apply(loaded(term.Size{Columns: 60, Rows: 12}), named(term.KeyEnter))
	m = opened(m, "3", message)
	m, cmds := apply(m, key('v'))
	raster := rasterOf(t, cmds)
	if raster.Remote {
		t.Fatal("the picture loads from the web unasked")
	}
	m, _ = apply(m, Rasterized{Request: raster, Bands: bands(4)})

	m, cmds = apply(m, key('i'))
	if len(cmds) != 2 || !cmds[1].(Rasterize).Remote {
		t.Fatalf("commands are %#v", cmds)
	}
	m, _ = apply(m, ImagesFetched{Request: cmds[0].(FetchImages), Images: map[string][]byte{}})
	expectLine(t, m, 11, "Loaded 0 of 1 remote images.")
}

func TestEverySizeDraws(t *testing.T) {
	long := plainMail(strings.Repeat("漢", 50))
	for _, columns := range []int{0, 1, 2, 5, 23, 99, 100, 101} {
		for _, rows := range []int{0, 1, 2, 3, 5, 9} {
			m, _ := apply(loaded(wide), named(term.KeyEnter))
			m = opened(m, "3", long)
			m, cmds := apply(m, Resized{Size: term.Size{Columns: columns, Rows: rows}})
			m = laidOut(m, cmds)
			for _, msg := range []Msg{key('G'), key('h'), key('j'), key('h'), key('j'), key('?'), clickAt(0, 0), wheelAt(0, 0, 1)} {
				m, _ = apply(m, msg)
				View(m, m.size)
			}
		}
	}
}

// typed presses the keys of text one by one.
func typed(m Model, text string) Model {
	for _, r := range text {
		m, _ = apply(m, key(r))
	}
	return m
}

func TestSearchingAFolderAndGoingBack(t *testing.T) {
	m, cmds := apply(loaded(wide), key('/'))
	expectCmds(t, cmds)
	m = typed(m, "from:ada is:unread")
	expectLine(t, m, 0, "Search: from:ada is:unread")
	expectLine(t, m, 15, "enter search  esc cancel")

	m, cmds = apply(m, named(term.KeyEnter))
	query := mail.Query{From: "ada", Unread: true}
	want := LoadFolder{ID: "in", Source: Search{"from:ada is:unread", query}, Limit: 50, Gen: 2}
	expectCmds(t, cmds, want)
	expectLine(t, m, 0, "Search: from:ada is:unread · searching…")

	m, _ = apply(m, answer(cmds[0], inbox[:1]))
	expectLine(t, m, 0, "Search: from:ada is:unread · 1 result")
	expectLine(t, m, 1, "Notes on the engine")
	if strings.Contains(screen(m), "Grace Hopper") {
		t.Errorf("a message that does not match is listed\n%s", screen(m))
	}

	// The same triage as in the folder.
	m, cmds = apply(m, key('s'))
	expectCmds(t, cmds, SetFlag{Folder: "in", ID: "3", Flag: FlagStar, On: false})

	// Reading keeps the search, and q goes back to it and then to the folder.
	m, cmds = apply(m, named(term.KeyEnter))
	m = opened(m, "3", notes)
	m, _ = apply(m, key('q'))
	expectLine(t, m, 0, "Search: from:ada is:unread · 1 result")
	m, cmds = apply(m, key('q'))
	expectCmds(t, cmds, LoadFolder{ID: "in", Limit: 50, Gen: 3})
	m, _ = apply(m, answer(cmds[0], inbox))
	expectLine(t, m, 0, "Inbox")
	expectLine(t, m, 2, "Grace Hopper")
}

func TestSearchPagesAndReloads(t *testing.T) {
	m := typed(loaded(wide), "/report")
	m, cmds := apply(m, named(term.KeyEnter))
	source := cmds[0].(LoadFolder).Source
	m, _ = apply(m, FolderLoaded{Request: cmds[0].(LoadFolder), Rows: numbered(0, 50), Total: 80})
	expectLine(t, m, 0, "Search: report · 80 results")

	m, cmds = apply(m, key('G'))
	expectCmds(t, cmds, LoadFolder{ID: "in", Source: source, Offset: 50, Limit: 50, Gen: 2})
	_, cmds = apply(m, key('r'))
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Source: source, Limit: 50, Gen: 3}, Watch{Folder: "in"})
}

func TestAQueryThatDoesNotParseStaysInTheField(t *testing.T) {
	m := typed(loaded(wide), "/size:10")
	m, cmds := apply(m, named(term.KeyEnter))
	expectCmds(t, cmds)
	expectLine(t, m, 0, "Search: size:10")
	expectLine(t, m, 1, "unknown operator size:")

	// Editing takes the complaint away, and esc leaves the folder as it was.
	m, _ = apply(m, named(term.KeyBackspace))
	if strings.Contains(screen(m), "unknown operator") {
		t.Errorf("the complaint stays\n%s", screen(m))
	}
	m, cmds = apply(m, named(term.KeyEscape))
	expectCmds(t, cmds)
	expectLine(t, m, 0, "Inbox")
}

func TestEditingTheQuery(t *testing.T) {
	m := typed(loaded(wide), "/hllo")
	m, _ = apply(m, named(term.KeyLeft), named(term.KeyLeft), named(term.KeyLeft), key('e'))
	expectLine(t, m, 0, "Search: hello")
	m, _ = apply(m, named(term.KeyRight), ctrl('u'))
	expectLine(t, m, 0, "Search: lo")
	m, _ = apply(m, Input{term.Paste{Text: "subject:\"a\nb\" "}})
	m, cmds := apply(m, named(term.KeyEnter))
	expectCmds(t, cmds, LoadFolder{ID: "in", Limit: 50, Gen: 2,
		Source: Search{`subject:"a b" lo`, mail.Query{Subject: "a b", Text: []string{"lo"}}}})

	// The field opens with the search that is listed.
	m, _ = apply(m, answer(cmds[0], nil), key('/'))
	expectLine(t, m, 0, `Search: subject:"a b" lo`)
}

func TestAnotherFolderEndsASearch(t *testing.T) {
	m := typed(loaded(wide), "/x")
	m, cmds := apply(m, named(term.KeyEnter))
	m, _ = apply(m, answer(cmds[0], nil))
	expectLine(t, m, 1, "No matches")
	_, cmds = apply(m, key('h'), key('j'))
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 3}, Watch{Folder: "ar"})
}

func TestTheListSaysWhetherItFollowsTheServer(t *testing.T) {
	m := loaded(wide)
	for _, step := range []struct {
		state WatchState
		want  string
	}{{WatchLive, "live"}, {WatchReconnecting, "reconnecting…"}, {WatchLive, "live"}} {
		m, _ = apply(m, Watching{Folder: "in", State: step.state})
		if got := line(m, 0); !strings.HasSuffix(strings.TrimRight(got, " "), step.want) {
			t.Errorf("the list's first line is %q, want %q at its end", got, step.want)
		}
	}
	m, _ = apply(m, Watching{Folder: "in", State: WatchOff, Why: "Live updates stopped. No such folder."})
	expectLine(t, m, 0, "off")
	expectLine(t, m, 15, "Live updates stopped. No such folder.")
}

func TestMailThatChangesKeepsTheSelectedMessage(t *testing.T) {
	m, cmds := apply(loaded(wide), key('j'))
	m, cmds = apply(m, named(term.KeyEnter))
	m = opened(m, "2", notes)

	m, cmds = apply(m, MailChanged{Folder: "in"})
	want := LoadFolder{ID: "in", Limit: 50, Gen: 2}
	expectCmds(t, cmds, LoadFolders{}, want)
	if strings.Contains(screen(m), "loading") {
		t.Errorf("a quiet reload says it is loading\n%s", screen(m))
	}
	arrived := append([]Row{{ID: "4", From: "Linus", Subject: "Just in", Unread: true}}, inbox...)
	m, _ = apply(m, answer(cmds[1], arrived))
	expectLine(t, m, 1, "Just in")
	expectLine(t, m, 3, "› ")
	expectLine(t, m, 3, "Grace Hopper")
	expectLine(t, m, 15, "j/k scroll") // the reader still has the keys
	expectScreenHas(t, m, "The full notes")

	// The message that is selected goes.
	m, cmds = apply(m, MailChanged{Folder: "in"})
	m, _ = apply(m, answer(cmds[1], []Row{arrived[0], inbox[0], inbox[2]}))
	expectLine(t, m, 3, "› ")
	expectLine(t, m, 3, "Lunch")
}

func TestFlagsChangedElsewhereUpdateTheRow(t *testing.T) {
	m, cmds := apply(loaded(wide), FlagsSeen{Folder: "in", ID: "2", Unread: false, Flagged: true})
	expectCmds(t, cmds, LoadFolders{})
	expectLine(t, m, 2, "★ A very long")
	expectLine(t, m, 0, "Inbox · 1 unread")
}

func TestEventsOfAFolderThatWasLeftAreDropped(t *testing.T) {
	m, cmds := apply(loaded(wide), key('h'), key('j'))
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 2}, Watch{Folder: "ar"})
	before := screen(m)
	m, cmds = apply(m, MailChanged{Folder: "in"}, FlagsSeen{Folder: "in", ID: "2"}, Watching{Folder: "in", State: WatchOff, Why: "gone"})
	expectCmds(t, cmds)
	if screen(m) != before {
		t.Errorf("screen is\n%s\nwant\n%s", screen(m), before)
	}
}

func expectScreenHas(t *testing.T, m Model, want string) {
	t.Helper()
	if !strings.Contains(screen(m), want) {
		t.Errorf("%q is not on screen\n%s", want, screen(m))
	}
}

// timers are the delays among cmds.
func timers(cmds []Cmd) []After {
	var out []After
	for _, c := range cmds {
		if after, ok := c.(After); ok {
			out = append(out, after)
		}
	}
	return out
}

// only returns the one delay among cmds.
func only(t *testing.T, cmds []Cmd) After {
	t.Helper()
	found := timers(cmds)
	if len(found) != 1 {
		t.Fatalf("want one delay, have %#v", cmds)
	}
	return found[0]
}

// resting lets the selection settle: it gives the screen with the preview asked
// for, and that request.
func resting(t *testing.T, m Model, msgs ...Msg) (Model, []Cmd) {
	t.Helper()
	m, cmds := apply(m, msgs...)
	return apply(m, only(t, cmds).Msg)
}

// selecting is the wide screen with the second message just selected.
func selecting(t *testing.T) (Model, []Cmd) {
	t.Helper()
	return apply(loaded(wide), key('j'))
}

func TestTheSelectedMessageIsPreviewedOnceTheSelectionRests(t *testing.T) {
	m, first := selecting(t)
	for _, c := range first {
		if _, ok := c.(OpenMessage); ok {
			t.Fatal("fetched before the selection rested")
		}
	}
	wait := only(t, first)
	if wait.Delay != 150*time.Millisecond {
		t.Errorf("delay %v", wait.Delay)
	}

	// The selection moved on: the row passed over is not fetched.
	m, second := apply(m, key('j'))
	m, cmds := apply(m, wait.Msg)
	expectCmds(t, cmds)

	m, cmds = apply(m, only(t, second).Msg)
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "1"})
	m, cmds = apply(m, MessageLoaded{Folder: "in", ID: "1", Mail: notes})
	m = laidOut(m, cmds)
	expectScreenHas(t, m, "The full notes")
	expectLine(t, m, 15, "j/k move") // the list keeps the keys

	// What arrives for a row that was left is not shown.
	m, _ = apply(m, key('k'), MessageLoaded{Folder: "in", ID: "2", Mail: plainMail("Late reply.")})
	if strings.Contains(screen(m), "Late reply.") {
		t.Errorf("a stale preview is shown\n%s", screen(m))
	}
}

// previewed is selecting with the preview up, and the delay that marks it read.
func previewed(t *testing.T) (Model, After) {
	t.Helper()
	m, cmds := resting(t, loaded(wide), Resized{Size: wide}, key('j'))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"})
	m, cmds = apply(m, MessageLoaded{Folder: "in", ID: "2", Mail: notes})
	var lay LayOut
	for _, c := range cmds {
		if l, ok := c.(LayOut); ok {
			lay = l
		}
	}
	m, cmds = apply(m, LaidOut{lay, render.Text(context.Background(), lay.Mail, render.TextOptions{Width: lay.Width}), nil})
	return m, only(t, cmds)
}

func TestAPreviewThatStaysUpIsMarkedRead(t *testing.T) {
	m, wait := previewed(t)
	if wait.Delay != time.Second {
		t.Errorf("delay %v", wait.Delay)
	}
	expectLine(t, m, 1, "Inbox             2")
	m, cmds := apply(m, wait.Msg)
	expectCmds(t, cmds, SetFlag{Folder: "in", ID: "2", Flag: FlagRead, On: true})
	expectLine(t, m, 1, "Inbox             1")
}

func TestAPreviewThatIsLeftInTimeStaysUnread(t *testing.T) {
	m, wait := previewed(t)
	m, _ = apply(m, key('j'))
	_, cmds := apply(m, wait.Msg)
	expectCmds(t, cmds)
}

func TestMarkedUnreadByHandStaysUnreadWhileSelected(t *testing.T) {
	m, wait := previewed(t)
	m, _ = apply(m, wait.Msg)
	m, _ = apply(m, key('u'))
	expectLine(t, m, 2, "▸● Grace Hopper")

	// Neither the old delay nor going to the folders and back marks it again.
	m, cmds := apply(m, wait.Msg)
	expectCmds(t, cmds)
	m, cmds = resting(t, m, key('h'), key('l'))
	m, cmds = apply(m, only(t, cmds).Msg)
	expectCmds(t, cmds)
	expectLine(t, m, 2, "▸● Grace Hopper")
}

func TestAMessageSeenBeforeIsPreviewedWithoutAskingAgain(t *testing.T) {
	m, _ := previewed(t)
	m, cmds := resting(t, m, key('j'))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "1"})
	m, cmds = resting(t, m, key('k'))
	for _, c := range cmds {
		if _, ok := c.(OpenMessage); ok {
			t.Errorf("asked again: %#v", c)
		}
	}
	m = laidOut(m, cmds)
	expectScreenHas(t, m, "The full notes")
}

func TestEnteringTheReaderTakesTheSelectedMessage(t *testing.T) {
	m, _ := selecting(t)
	m, cmds := apply(m, key('l'))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"})
	expectLine(t, m, 15, "j/k scroll")
}

func TestASearchResultIsPreviewedToo(t *testing.T) {
	m := typed(loaded(wide), "/x")
	m, cmds := apply(m, named(term.KeyEnter))
	_, cmds = resting(t, m, answer(cmds[0], inbox[1:]))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"})
}

func TestOneNarrowPaneHasNoPreview(t *testing.T) {
	m, cmds := apply(loaded(narrow), key('j'))
	if len(timers(cmds)) != 0 {
		t.Errorf("delays on a narrow screen: %#v", cmds)
	}
	m, cmds = apply(m, key('l'))
	expectCmds(t, cmds)
	expectLine(t, m, 2, "Grace Hopper")
}

// previewAll lets the selection made by cmds settle and answers what its
// preview asks for. It returns the delays that start once the preview is up.
func previewAll(t *testing.T, m Model, cmds []Cmd) (Model, []After) {
	t.Helper()
	m, cmds = apply(m, only(t, cmds).Msg)
	for _, c := range cmds {
		if open, ok := c.(OpenMessage); ok {
			m, cmds = apply(m, MessageLoaded{Folder: open.Folder, ID: open.ID, Mail: notes})
		}
	}
	for _, c := range cmds {
		if lay, ok := c.(LayOut); ok {
			m, cmds = apply(m, LaidOut{lay, render.Text(context.Background(), lay.Mail, render.TextOptions{Width: lay.Width}), nil})
		}
	}
	expectScreenHas(t, m, "The full notes")
	return m, timers(cmds)
}

// marks reports whether the preview that follows cmds goes on to mark its
// message read.
func marks(t *testing.T, m Model, cmds []Cmd) bool {
	t.Helper()
	m, dwells := previewAll(t, m, cmds)
	for _, wait := range dwells {
		_, after := apply(m, wait.Msg)
		for _, c := range after {
			if set, ok := c.(SetFlag); ok && set.Flag == FlagRead && set.On {
				return true
			}
		}
	}
	return false
}

// opening is the wide inbox as a block first shows it.
func opening(t *testing.T) (Model, []Cmd) {
	t.Helper()
	m, _ := New()
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{folders})
	return apply(m, answer(cmds[0], inbox))
}

func TestASelectionThatTheUserDidNotMakeIsPreviewedAndStaysUnread(t *testing.T) {
	for name, place := range map[string]func(t *testing.T) (Model, []Cmd){
		"a block that opens": opening,
		"a change of folder": func(t *testing.T) (Model, []Cmd) {
			m, cmds := apply(loaded(wide), key('h'), key('j'), key('k'))
			m, _ = apply(m, key('l'))
			return apply(m, answer(cmds[0], inbox))
		},
		"search results": func(t *testing.T) (Model, []Cmd) {
			m, cmds := apply(typed(loaded(wide), "/x"), named(term.KeyEnter))
			return apply(m, answer(cmds[0], inbox))
		},
		"a folder listed again because it changed": func(t *testing.T) (Model, []Cmd) {
			m, cmds := apply(loaded(wide), named(term.KeyEnter))
			m, cmds = apply(m, Failed{Cmd: cmds[0], Text: "changed", Stale: true})
			return apply(m, answer(cmds[1], inbox))
		},
		"a chosen message that goes from the folder": func(t *testing.T) (Model, []Cmd) {
			m, _ := apply(loaded(wide), key('j'))
			m, cmds := apply(m, MailChanged{Folder: "in"})
			return apply(m, answer(cmds[1], []Row{inbox[0], inbox[2]}))
		},
		"the message after one that was archived": func(t *testing.T) (Model, []Cmd) {
			m, _ := apply(loaded(wide), FoldersLoaded{filing})
			return apply(m, key('j'), key('k'), key('e'))
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, cmds := place(t)
			if marks(t, m, cmds) {
				t.Error("marked read")
			}
		})
	}
}

func TestMailThatArrivesAboveAnUnchosenSelectionMarksNothing(t *testing.T) {
	m, cmds := opening(t)
	m, dwells := previewAll(t, m, cmds)
	if len(dwells) != 0 {
		t.Fatalf("delays for a selection nobody made: %#v", dwells)
	}
	m, cmds = apply(m, MailChanged{Folder: "in"})
	arrived := append([]Row{{ID: "4", From: "Linus", Subject: "Just in", Unread: true}}, inbox...)
	m, cmds = apply(m, answer(cmds[1], arrived))
	if len(timers(cmds)) != 0 {
		t.Errorf("delays after mail arrived: %#v", cmds)
	}
	expectLine(t, m, 2, "▸● Ada Lovelace")
}

func TestASelectionThatTheUserMadeIsMarkedRead(t *testing.T) {
	for name, choose := range map[string]Msg{
		"a key that lands where the selection is": key('k'),
		"a click on another row":                  clickAt(40, 2),
		"focusing the reader":                     key('l'),
		"a click in the reader":                   clickAt(40, 12),
		"flagging":                                key('s'),
	} {
		t.Run(name, func(t *testing.T) {
			m, cmds := opening(t)
			m, _ = previewAll(t, m, cmds)
			m, cmds = apply(m, choose)
			if name == "a click on another row" {
				if !marks(t, m, cmds) {
					t.Error("stays unread")
				}
				return
			}
			wait := only(t, cmds)
			_, cmds = apply(m, wait.Msg)
			expectCmds(t, cmds, SetFlag{Folder: "in", ID: "3", Flag: FlagRead, On: true})
		})
	}
}

func TestAVeryLongHeaderDoesNotStallTheScreen(t *testing.T) {
	long := plainMail("Hello.")
	long.Subject = strings.Repeat("a", 1<<20)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m, _ := apply(loaded(wide), named(term.KeyEnter))
		opened(m, "3", long)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still laying out the header after 10s")
	}
}

package ui

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"rex-mail/internal/mail"
	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

func TestStartingUp(t *testing.T) {
	m, cmds := New()
	expectCmds(t, cmds, LoadFolders{})
	m, _ = apply(m, Resized{Size: wide})
	expectLine(t, m, 1, "Loading…")

	m, cmds = apply(m, FoldersLoaded{Folders: folders})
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

  Press ctrl+r to try again.


 enter read  e archive  d del  q folders  ? help
`)
	m, cmds := apply(m, ctrl('r'))
	expectCmds(t, cmds, LoadFolders{})
	expectLine(t, m, 1, "Loading…")
}

func TestSetupNeeded(t *testing.T) {
	m, _ := New()
	m, _ = apply(m, Resized{Size: narrow}, SetupNeeded{File: "/home/ada/config.toml", Problem: "The file does not exist.", Fix: "Create it, then press ctrl+r."})
	expectScreen(t, m, `
 rex-mail is not set up

 /home/ada/config.toml
 The file does not exist.

 Create it, then press ctrl+r.

 ctrl+r reload  ? help
`)
	// There is nothing to move around in.
	m, cmds := apply(m, key('j'), named(tea.KeyEnter), clickAt(3, 2))
	expectCmds(t, cmds)

	m, cmds = apply(m, ctrl('r'))
	expectCmds(t, cmds, LoadFolders{})
	m, cmds = apply(m, FoldersLoaded{Folders: folders})
	m, _ = apply(m, answer(cmds[0], inbox))
	expectLine(t, m, 1, "Ada Lovelace")
}

func TestAFolderThatFailsToLoad(t *testing.T) {
	m, _ := New()
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{Folders: folders})
	m, _ = apply(m, Failed{Cmd: cmds[0], Text: "Cannot reach mail.example.org."})
	expectLine(t, m, 1, "Cannot reach mail.example.org.")
	expectLine(t, m, 3, "Press ctrl+r to try again.")

	m, cmds = apply(m, ctrl('r'))
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2}, Watch{Folder: "in"})
	expectLine(t, m, 1, "Loading…")
}

func TestReloadKeepsWhatIsOnScreenUntilTheAnswer(t *testing.T) {
	m, cmds := apply(loaded(wide), key('j'), ctrl('r'))
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2}, Watch{Folder: "in"})
	expectLine(t, m, 0, "Inbox · 1 unread · loading…")
	expectLine(t, m, 2, "▸  Grace Hopper")

	failure, _ := apply(m, Failed{Cmd: cmds[1], Text: "connection lost"})
	expectLine(t, failure, 0, "not up to date")
	expectLine(t, failure, 2, "▸  Grace Hopper")
	expectLine(t, failure, 15, "connection lost")

	// Mail that has arrived does not move the selection to another message.
	m, _ = apply(m, answer(cmds[1], append([]Row{{ID: "4", From: "Newcomer", Unread: true}}, inbox...)))
	expectLine(t, m, 3, "▸  Grace Hopper")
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
	m, _ = apply(m, key('l'), named(tea.KeyEnter), key('h'), key('h'), key('j'),
		MessageLoaded{Folder: "in", ID: "3", Mail: notes})
	expectLine(t, m, 8, "Press enter on a message to read it.")
}

func TestTheNextPageLoadsNearTheEnd(t *testing.T) {
	m, _ := New()
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{Folders: folders})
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
	m, cmds := apply(loaded(wide), named(tea.KeyEnter))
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
	m, _ = apply(m, key('j'), named(tea.KeyEnter))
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
	m, _ = apply(m, named(tea.KeyEscape))
	expectScreen(t, m, `
 Mail
▸ Inbox                                         1
  Archive




 j/k folder  enter open  ctrl+r reload  ? help
`)
}

func TestSelectionMovesAndStaysOnScreen(t *testing.T) {
	m := loaded(term.Size{Columns: 50, Rows: 4}) // two messages fit
	for _, step := range []struct {
		msg      Msg
		selected string
	}{
		{key('j'), "Grace"},
		{named(tea.KeyDown), "漢字"},
		{key('j'), "漢字"},
		{key('k'), "Grace"},
		{key('g'), "Ada"},
		{named(tea.KeyUp), "Ada"},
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
	m, _ = apply(m, named(tea.KeyTab), named(tea.KeyTab))
	foldersBar := focus(m)
	if foldersBar == list {
		t.Fatal("tab from the list did not move to the folders")
	}
	m, _ = apply(m, key('l'))
	if focus(m) != list {
		t.Errorf("right of the list: %q", focus(m))
	}

	m, _ = apply(m, named(tea.KeyEnter))
	readerBar := focus(m)
	for _, step := range []struct {
		msg  Msg
		want string
	}{
		{key('h'), list},
		{key('h'), foldersBar},
		{key('h'), foldersBar},
		{named(tea.KeyRight), list},
		{named(tea.KeyTab), readerBar},
		{named(tea.KeyTab), foldersBar},
		{Input{tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}}, readerBar},
		{key('q'), list},
		{named(tea.KeyEnter), readerBar}, // the message that is open already
		{named(tea.KeyEscape), list},
	} {
		m, _ = apply(m, step.msg)
		if focus(m) != step.want {
			t.Errorf("after %v: %q, want %q", step.msg, focus(m), step.want)
		}
	}
}

func TestChangingFolder(t *testing.T) {
	m, _ := apply(loaded(wide), named(tea.KeyEnter), key('h'), key('h'))
	m, cmds := apply(m, key('j'))
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 2}, Watch{Folder: "ar"})
	expectLine(t, m, 1, "Loading…")
	expectLine(t, m, 8, "Press enter on a message to read it.")

	m, _ = apply(m, answer(cmds[0], []Row{{ID: "9", From: "Alan", Subject: "Old news"}}))
	expectLine(t, m, 1, "Old news")
}

func TestFoldersArrivingAgainKeepTheSelectedOne(t *testing.T) {
	m, cmds := apply(loaded(wide), FoldersLoaded{Folders: []Folder{{ID: "new", Name: "Urgent"}, {ID: "in", Name: "Inbox", Unread: 3}}})
	expectCmds(t, cmds)
	expectLine(t, m, 2, "› Inbox             3")
}

func TestScrollingAMessage(t *testing.T) {
	var long []string
	for i := range 30 {
		long = append(long, "line "+strconv.Itoa(i))
	}
	// Rows 1 to 6 show the message, under two lines of header.
	m, _ := apply(loaded(narrow), named(tea.KeyEnter))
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
	m, _ := apply(loaded(term.Size{Columns: 50, Rows: 20}), named(tea.KeyEnter))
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
		if cell := View(m, m.size).Cell(x, y); cell.Style.Attrs&uv.AttrBold == 0 {
			t.Errorf("%q at %d,%d is not bold", cell.Content, x, y)
		}
	}
}

func TestAResizeLaysTheMessageOutAgain(t *testing.T) {
	words := plainMail(strings.Repeat("word ", 40))
	m, _ := apply(loaded(narrow), named(tea.KeyEnter))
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
	expectCmds(t, cmds, SetFlag{Folder: "in", ID: "2", Flag: FlagRead, On: true})
	expectLine(t, m, 2, "▸  Grace Hopper")
	m, cmds = apply(m, clickAt(40, 2))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"})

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
	m, _ := apply(loaded(wide), named(tea.KeyEnter),
		Failed{Cmd: OpenMessage{Folder: "in", ID: "3"}, Text: "connection lost"})
	expectLine(t, m, 8, "connection lost")
	expectLine(t, m, 10, "Press ctrl+r to try again.")
	entered, cmds := apply(m, key('h'), named(tea.KeyEnter))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "3"})
	expectLine(t, entered, 8, "Loading…")
	m, cmds = apply(m, ctrl('r'))
	expectCmds(t, cmds, LoadFolders{}, LoadFolder{ID: "in", Limit: 50, Gen: 2}, OpenMessage{Folder: "in", ID: "3"}, Watch{Folder: "in"})
	expectLine(t, m, 8, "Loading…")
}

func TestAStaleFolderIsListedAgain(t *testing.T) {
	m, cmds := apply(loaded(wide), named(tea.KeyEnter))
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
	m, cmds := apply(m, key('j'), named(tea.KeyEnter))
	expectCmds(t, cmds)
	m, _ = apply(m, key('q'))
	expectLine(t, m, 1, "▸● Ada Lovelace")
}

func TestPastedTextIsNotRunAsKeys(t *testing.T) {
	m := loaded(wide)
	after, cmds := apply(m, Input{tea.PasteMsg{Content: "jj\r?"}})
	expectCmds(t, cmds)
	if screen(after) != screen(m) {
		t.Errorf("a paste changed the screen\n%s", screen(after))
	}
}

func TestEverySizeDraws(t *testing.T) {
	long := plainMail(strings.Repeat("漢", 50))
	for _, columns := range []int{0, 1, 2, 5, 23, 99, 100, 101} {
		for _, rows := range []int{0, 1, 2, 3, 5, 9} {
			m, _ := apply(loaded(wide), named(tea.KeyEnter))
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

func TestAVeryLongHeaderDoesNotStallTheScreen(t *testing.T) {
	long := plainMail("Hello.")
	long.Subject = strings.Repeat("a", 1<<20)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m, _ := apply(loaded(wide), named(tea.KeyEnter))
		opened(m, "3", long)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still laying out the header after 10s")
	}
}

func TestVimScrollKeysMoveByWhatIsOnScreen(t *testing.T) {
	// The list shows 5 messages here and the folder pane 14 folders.
	at := func(m Model) MessageID {
		row, _ := m.selected()
		return row.ID
	}
	m := listing(wide, numbered(0, 40))
	for _, step := range []struct {
		key  rune
		want MessageID
	}{{'f', "m5"}, {'d', "m7"}, {'b', "m2"}, {'u', "m0"}, {'b', "m0"}} {
		var cmds []Cmd
		m, cmds = apply(m, ctrl(step.key))
		if at(m) != step.want {
			t.Errorf("ctrl+%c selects %s, want %s", step.key, at(m), step.want)
		}
		expectCmds(t, cmds)
	}

	unread := numbered(0, 40)
	for i := range unread {
		unread[i].Unread = true
	}
	_, cmds := apply(listing(wide, unread), ctrl('f'))
	expectReads(t, cmds, "m5") // only where it lands

	text := ""
	for i := range 100 {
		text += "line " + strconv.Itoa(i) + "\n"
	}
	r, _ := apply(loaded(wide), named(tea.KeyEnter))
	r = opened(r, "3", plainMail(text))
	height := r.height(PaneReader)
	for _, step := range []struct {
		key  rune
		want int
	}{{'f', height}, {'d', height + height/2}, {'b', height / 2}, {'u', 0}} {
		r, _ = apply(r, ctrl(step.key))
		if r.top() != step.want {
			t.Errorf("ctrl+%c scrolls the reader to %d, want %d", step.key, r.top(), step.want)
		}
	}

	var many []Folder
	for i := range 40 {
		many = append(many, Folder{ID: FolderID("f" + strconv.Itoa(i)), Name: "folder"})
	}
	f, _ := apply(loaded(wide), FoldersLoaded{Folders: many}, key('h'), ctrl('f'))
	if f.current() != "f14" {
		t.Errorf("ctrl+f in the folders selects %s", f.current())
	}
	f, _ = apply(f, ctrl('u'))
	if f.current() != "f7" {
		t.Errorf("ctrl+u in the folders selects %s", f.current())
	}
}

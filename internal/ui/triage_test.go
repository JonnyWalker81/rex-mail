package ui

import (
	"strings"
	"testing"

	"rex-mail/internal/term"
)

// filing is folders that triage keys have somewhere to move to.
var filing = []Folder{
	{ID: "in", Name: "Inbox", Unread: 2},
	{ID: "ar", Name: "Archive", Role: RoleArchive},
	{ID: "tr", Name: "Trash", Role: RoleTrash},
	{ID: "pr", Name: "Projects", Unread: 1},
}

// filed is a wide screen with the inbox of filing listed.
func filed() Model {
	m, _ := apply(loaded(wide), FoldersLoaded{Folders: filing})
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
		setup []Msg
		keys  []Msg
		cmd   Cmd
		want  map[int]string // lines of the screen afterwards
	}{
		"read": {nil, []Msg{key('u')}, ada(FlagRead, true), map[int]string{
			0: "Inbox · 1 unread", 1: "▸  Ada Lovelace     ★ 📎 Notes"}},
		// k marks it read first, so that s does the one thing.
		"unflag": {[]Msg{key('k')}, []Msg{key('s')}, ada(FlagStar, false), map[int]string{
			1: "▸  Ada Lovelace     📎 Notes"}},
		"archive": {nil, []Msg{key('e')}, moved("ar"), map[int]string{
			0: "Inbox · 1 unread", 1: "▸● Grace Hopper", 2: "Archive           1", 3: "Trash               │"}},
		"delete": {nil, []Msg{key('d')}, moved("tr"), map[int]string{
			1: "▸● Grace Hopper", 3: "Trash             1"}},
		"delete with #": {nil, []Msg{key('#')}, moved("tr"), map[int]string{
			1: "▸● Grace Hopper", 3: "Trash             1"}},
		"move": {nil, []Msg{key('m'), key('P'), key('r'), key('o'), named(term.KeyEnter)}, moved("pr"), map[int]string{
			1: "▸● Grace Hopper", 4: "Projects          2"}},
	} {
		t.Run(name, func(t *testing.T) {
			before, _ := apply(filed(), tt.setup...)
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
				// Moving there reads it, which is taken back here.
				moved, read := apply(before, key('j'))
				restored, _ = apply(moved, Failed{Cmd: read[0]})
			}
			if above(undone) != above(restored) {
				t.Errorf("after the failure the screen is\n%s\nwant\n%s", screen(undone), screen(restored))
			}
		})
	}
}

func TestChangesThatFailOneAfterAnother(t *testing.T) {
	// The server never made either, so neither may stick.
	before, _ := apply(filed(), key('k'))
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
	m, cmds := apply(filed(), ctrl('r'))
	listing := cmds[1]
	m, moves := apply(m, key('e'))
	// This was listed before the server moved the message.
	m, _ = apply(m, answer(listing, inbox), FoldersLoaded{Folders: filing})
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
		m, cmds := apply(loaded(wide), FoldersLoaded{Folders: []Folder{{ID: "in", Name: "Here", Role: tt.role}}}, key(tt.key))
		expectCmds(t, cmds)
		expectLine(t, m, 15, tt.want)
	}
}

func TestArchivingIntoAllMail(t *testing.T) {
	// Gmail's All Mail holds the message already, so its count stays.
	m, _ := apply(loaded(wide), FoldersLoaded{Folders: []Folder{{ID: "in", Name: "Inbox", Unread: 2}, {ID: "all", Name: "All Mail", Unread: 7, Role: RoleAll}}})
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
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{Folders: filing})
	m, _ = apply(m, FolderLoaded{Request: cmds[0].(LoadFolder), Rows: numbered(0, 50), Total: 80})
	for range 39 {
		m, _ = apply(m, key('j'))
	}
	// One message fewer is listed, and will be on the server.
	m, cmds = apply(m, key('e'))
	expectCmds(t, cmds, Move{Folder: "in", ID: "m39", Dest: "ar"}, LoadFolder{ID: "in", Offset: 49, Limit: 50, Gen: 1})
}

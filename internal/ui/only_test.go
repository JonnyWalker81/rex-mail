package ui

import (
	"slices"
	"strings"
	"testing"

	"rex-mail/internal/mail"
	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

var alonePlace = Place{Account: "home", Folder: "INBOX", UIDValidity: 7, UID: 98, View: ViewReader, Only: true}

var alone = []Folder{{ID: "in", Key: "INBOX", Name: "Inbox", Unread: 3, Role: RoleInbox}, {ID: "ar", Key: "Archive", Name: "Archive", Role: RoleArchive}}

// lonely is a block of message 98 on a screen of size, with the message and the
// list answered, and every command it gave.
func lonely(t *testing.T, size term.Size, chosen bool) (Model, []Cmd) {
	t.Helper()
	m, _ := New()
	m, _ = apply(m, Resized{Size: size}, Go{Place: alonePlace, Chosen: chosen})
	m, cmds := apply(m, FoldersLoaded{Folders: alone, Accounts: two, Request: LoadFolders{Account: "home", Switch: 1, Fallback: true}})
	load := cmds[1].(LoadFolder)
	message := readable(98)
	message.Mail = render.Mail{Subject: "Quarterly numbers", From: []mail.Address{{Email: "ada@example.org"}},
		Plain: "Hello.", Attachments: []render.Attachment{{Name: "q4.pdf", Size: 1700}}}
	m, got := apply(m, message)
	all := slices.Concat(cmds, got)
	m = laidOut(m, got)
	m, listed := apply(m, FolderLoaded{Request: load, Rows: uids(100, 51), Total: 100})
	return m, append(all, listed...)
}

func TestABlockOfOneMessageShowsNoFolderOrList(t *testing.T) {
	for _, columns := range []int{80, 200} {
		m, cmds := lonely(t, term.Size{Columns: columns, Rows: 20}, false)
		expectLine(t, m, 0, "From:    ada@example.org")
		for _, want := range []string{"Subject: Quarterly numbers", "Files:   q4.pdf (1.7 KB)", "Hello.", "● unread  q close"} {
			expectScreenHas(t, m, want)
		}
		for _, not := range []string{"Inbox", "Archive", "│", "▸", "›", "‹"} {
			if strings.Contains(screen(m), not) {
				t.Errorf("%d columns: %q is on screen\n%s", columns, not, screen(m))
			}
		}
		if len(readMarksIn(cmds)) != 0 {
			t.Errorf("marked %v", readMarksIn(cmds))
		}
		if place, ok := m.Place(); !ok || place != alonePlace {
			t.Errorf("at %+v, want %+v", place, alonePlace)
		}
	}
}

func TestABlockOfOneMessageMarksNothing(t *testing.T) {
	m, cmds := lonely(t, wide, true)
	for _, msg := range []Msg{key('j'), key('k'), key('v'), key('v'), key('l'), key('h'), named(term.KeyEnter), clickAt(3, 3), Settled{1}} {
		var more []Cmd
		m, more = apply(m, msg)
		cmds = append(cmds, more...)
	}
	if len(readMarksIn(cmds)) != 0 {
		t.Errorf("marked %v", readMarksIn(cmds))
	}
}

func TestABlockOfOneMessageHasNoListKeys(t *testing.T) {
	m, _ := lonely(t, wide, false)
	before := screen(m)
	for _, r := range "/a][tfhl" {
		next, cmds := apply(m, key(r))
		if expectCmds(t, cmds); screen(next) != before {
			t.Errorf("%c changed the screen\n%s", r, screen(next))
		}
	}
	_, cmds := apply(m, PopOutCurrent{})
	expectCmds(t, cmds)
}

func TestQAndEscCloseABlockOfOneMessage(t *testing.T) {
	m, _ := lonely(t, wide, false)
	for _, msg := range []Msg{key('q'), named(term.KeyEscape)} {
		_, cmds := apply(m, msg)
		expectCmds(t, cmds, CloseBlock{})
	}
	help, _ := apply(m, key('?'))
	expectScreenHas(t, help, "archive and close")
	_, cmds := apply(help, key('q'))
	expectCmds(t, cmds)
}

func TestTriageClosesABlockOfOneMessageOnceTheServerHasMovedIt(t *testing.T) {
	for _, keys := range []string{"e", "m\r"} {
		m, _ := lonely(t, wide, false)
		var cmds []Cmd
		for _, r := range keys {
			msg := key(r)
			if r == '\r' {
				msg = named(term.KeyEnter)
			}
			m, cmds = apply(m, msg)
		}
		move, ok := cmds[0].(Move)
		if !ok || move.Dest != "ar" {
			t.Fatalf("%q asked %v", keys, cmds)
		}
		expectScreenHas(t, m, "Hello.")
		_, again := apply(m, key('e'))
		expectCmds(t, again)

		_, cmds = apply(m, Changed{move})
		expectCmds(t, cmds, CloseBlock{})
		kept, cmds := apply(m, Failed{Cmd: move, Text: "No."})
		expectCmds(t, cmds)
		expectScreenHas(t, kept, "Could not move the message. No.")
		expectScreenHas(t, kept, "Hello.")
	}
}

func TestAFlagSetElsewhereShowsOnOneMessage(t *testing.T) {
	m, _ := lonely(t, wide, false)
	m, _ = apply(m, FlagsSeen{Folder: "in", ID: readable(98).ID, Flagged: true})
	expectScreenHas(t, m, "★ flagged  q close")
	if strings.Contains(screen(m), "unread") {
		t.Error("still unread")
	}
}

func TestOneMessageThatIsGoneSaysSo(t *testing.T) {
	const notice = "This message is no longer in Inbox."
	m, _ := lonely(t, wide, false)
	m, cmds := apply(m, MailChanged{"in"})
	without := slices.DeleteFunc(uids(100, 51), func(r Row) bool { return r.UID == 98 })
	expunged, _ := apply(m, answer(cmds[1], without))

	fresh, _ := New()
	fresh, _ = apply(fresh, Resized{Size: wide}, Go{Place: alonePlace})
	fresh, cmds = apply(fresh, FoldersLoaded{Folders: alone, Accounts: two, Request: LoadFolders{Account: "home", Switch: 1, Fallback: true}})
	refused, _ := apply(fresh, Failed{Cmd: cmds[0], Text: "no such message", Gone: true})

	for _, m := range []Model{expunged, refused} {
		expectScreenHas(t, m, notice)
		if bar := strings.TrimSpace(line(m, m.size.Rows-1)); bar != "q close" {
			t.Errorf("the key bar offers %q", bar)
		}
		if _, ok := m.Place(); ok {
			t.Error("the place of a gone message replaces the saved one")
		}
		for _, r := range "eudsmA" {
			_, cmds := apply(m, key(r))
			expectCmds(t, cmds)
		}
		_, cmds := apply(m, key('q'))
		expectCmds(t, cmds, CloseBlock{})
	}
}

func TestOneMessageBelowWhatIsListedIsNotTakenForGone(t *testing.T) {
	m, _ := lonely(t, wide, false)
	m, cmds := apply(m, MailChanged{"in"})
	m, _ = apply(m, FolderLoaded{Request: cmds[1].(LoadFolder), Rows: uids(200, 151), Total: 200})
	expectScreenHas(t, m, "Hello.")
}

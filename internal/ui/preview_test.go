package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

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

package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"rex-mail/internal/render"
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

// previewed is selecting with the preview up.
func previewed(t *testing.T) Model {
	t.Helper()
	m, cmds := resting(t, loaded(wide), Resized{Size: wide}, key('j'))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"})
	return opened(m, "2", notes)
}

// reads are the messages that cmds mark read.
func reads(cmds []Cmd) []MessageID {
	var out []MessageID
	for _, c := range cmds {
		if set, ok := c.(SetFlag); ok && set.Flag == FlagRead && set.On {
			out = append(out, set.ID)
		}
	}
	return out
}

func expectReads(t *testing.T, cmds []Cmd, want ...MessageID) {
	t.Helper()
	if got := reads(cmds); !slices.Equal(got, want) {
		t.Errorf("marked %v read, want %v", got, want)
	}
}

func TestMarkedUnreadByHandStaysUnreadWhileSelected(t *testing.T) {
	m, cmds := apply(loaded(wide), key('k'))
	expectReads(t, cmds, "3")
	m, cmds = apply(m, key('u'))
	expectCmds(t, cmds, SetFlag{Folder: "in", ID: "3", Flag: FlagRead, On: false})
	expectLine(t, m, 1, "▸● Ada Lovelace")

	// Nothing short of opening it or leaving it marks it again.
	for _, msg := range []Msg{key('k'), key('g'), key('l'), key('h'), key('s'), clickAt(40, 12), key('h'), key('h'), key('l')} {
		m, cmds = apply(m, msg)
		expectReads(t, cmds)
	}
	m, cmds = apply(m, key('j'), key('k'))
	expectReads(t, cmds, "3")

	m, _ = apply(m, key('u'))
	_, cmds = apply(m, named(tea.KeyEnter))
	expectReads(t, cmds, "3")
}

func TestAMessageSeenBeforeIsPreviewedWithoutAskingAgain(t *testing.T) {
	m := previewed(t)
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
	m, cmds := apply(m, named(tea.KeyEnter))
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
// preview asks for. It returns every command that this led to.
func previewAll(t *testing.T, m Model, cmds []Cmd) (Model, []Cmd) {
	t.Helper()
	all := slices.Clone(cmds)
	feed := func(msg Msg) {
		m, cmds = apply(m, msg)
		all = append(all, cmds...)
	}
	feed(only(t, cmds).Msg)
	for _, c := range cmds {
		if open, ok := c.(OpenMessage); ok {
			feed(MessageLoaded{Folder: open.Folder, ID: open.ID, Mail: notes})
		}
	}
	for _, c := range cmds {
		if lay, ok := c.(LayOut); ok {
			feed(LaidOut{lay, render.Text(context.Background(), lay.Mail, render.TextOptions{Width: lay.Width}), nil})
		}
	}
	expectScreenHas(t, m, "The full notes")
	return m, all
}

// opening is the wide inbox as a block first shows it.
func opening(t *testing.T) (Model, []Cmd) {
	t.Helper()
	m, _ := New()
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{Folders: folders})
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
			m, cmds := apply(typed(loaded(wide), "/x"), named(tea.KeyEnter))
			return apply(m, answer(cmds[0], inbox))
		},
		"a folder listed again because it changed": func(t *testing.T) (Model, []Cmd) {
			m, cmds := apply(loaded(wide), named(tea.KeyEnter))
			m, cmds = apply(m, Failed{Cmd: cmds[0], Text: "changed", Stale: true})
			return apply(m, answer(cmds[1], inbox))
		},
		"a chosen message that goes from the folder": func(t *testing.T) (Model, []Cmd) {
			m, _ := apply(loaded(wide), key('k'))
			m, cmds := apply(m, MailChanged{Folder: "in"})
			return apply(m, answer(cmds[1], inbox[1:]))
		},
		"the message after one that was archived": func(t *testing.T) (Model, []Cmd) {
			m, _ := apply(loaded(wide), FoldersLoaded{Folders: filing})
			return apply(m, key('e'))
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, cmds := place(t)
			_, all := previewAll(t, m, cmds)
			expectReads(t, all)
		})
	}
}

func TestMailThatArrivesAboveAnUnchosenSelectionMarksNothing(t *testing.T) {
	m, cmds := opening(t)
	m, _ = previewAll(t, m, cmds)
	m, cmds = apply(m, MailChanged{Folder: "in"})
	arrived := append([]Row{{ID: "4", From: "Linus", Subject: "Just in", Unread: true}}, inbox...)
	m, cmds = apply(m, answer(cmds[1], arrived))
	expectReads(t, cmds)
	if len(timers(cmds)) != 0 {
		t.Errorf("delays after mail arrived: %#v", cmds)
	}
	expectLine(t, m, 2, "▸● Ada Lovelace")
}

func TestASelectionThatTheUserMakesIsReadAtOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		do   Msg
		want MessageID
	}{
		"moving onto it": {key('j'), "2"},
		"a key that lands where the selection is": {key('k'), "3"},
		"a click on another row":                  {clickAt(40, 2), "2"},
		"focusing the reader":                     {key('l'), "3"},
		"a click in the reader":                   {clickAt(40, 12), "3"},
		"flagging":                                {key('s'), "3"},
	} {
		t.Run(name, func(t *testing.T) {
			m, cmds := opening(t)
			m, _ = previewAll(t, m, cmds)
			_, cmds = apply(m, tt.do)
			expectReads(t, cmds, tt.want)
		})
	}
}

func TestImagesPictureAndSourceWorkFromThePreview(t *testing.T) {
	remote := render.Mail{HTML: `<p>News <img src="https://example.com/a.png" alt="a"></p>`}
	m, cmds := resting(t, loaded(wide), Resized{Size: wide}, key('j'))
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"})
	m = opened(m, "2", remote)
	expectLine(t, m, 15, "i images")

	fetched, cmds := apply(m, key('i'))
	expectCmds(t, cmds, FetchImages{Folder: "in", ID: "2", URLs: []string{"https://example.com/a.png"}})
	expectLine(t, fetched, 2, "▸  Grace Hopper") // the list keeps the keys

	_, cmds = apply(m, key('v'))
	if cmds = notLater(cmds); len(cmds) != 1 {
		t.Errorf("v asks for %#v", cmds)
	} else if _, ok := cmds[0].(Rasterize); !ok {
		t.Errorf("v asks for %#v", cmds)
	}
	source, _ := apply(m, key('S'))
	expectLine(t, source, 15, "j/k move")
	if screen(source) == screen(m) {
		t.Errorf("S shows the same\n%s", screen(source))
	}

	// Another message starts blocked, and i waits for its preview.
	moved, cmds := apply(fetched, key('j'))
	_, cmds = apply(moved, key('i'))
	expectCmds(t, cmds)
}

func TestImagesFromThePreviewOfAnUnchosenMessageReadsIt(t *testing.T) {
	m, cmds := opening(t)
	m, cmds = apply(m, only(t, cmds).Msg)
	m = opened(m, "3", render.Mail{HTML: `<img src="https://example.com/a.png">`})
	_, cmds = apply(m, key('i'))
	expectReads(t, cmds, "3")
}

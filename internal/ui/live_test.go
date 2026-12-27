package ui

import (
	"strings"
	"testing"

	"rex-mail/internal/term"
)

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

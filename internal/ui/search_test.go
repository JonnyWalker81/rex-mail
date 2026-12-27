package ui

import (
	"strings"
	"testing"

	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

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
	expectCmds(t, cmds, SetFlag{Folder: "in", ID: "3", Flag: FlagStar, On: false}, SetFlag{Folder: "in", ID: "3", Flag: FlagRead, On: true})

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
	_, cmds = apply(m, ctrl('r'))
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

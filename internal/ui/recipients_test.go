package ui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

// reviewing is the review pane of draft on a screen, drawn once.
func reviewing(size term.Size, draft Outgoing) Model {
	draft.ID, draft.State, draft.Account = "d", OutgoingReview, "dev"
	m, _ := apply(loaded(size), Outbox{Items: []Outgoing{draft}}, ShowDraft{ID: "d"})
	return m.Shown()
}

func sends(cmds []Cmd) bool {
	return slices.ContainsFunc(cmds, func(c Cmd) bool { do, ok := c.(DraftDo); return ok && do.Act == DraftSend })
}

// addresses is n of them.
func addresses(n int) (out []mail.Address) {
	for i := range n {
		out = append(out, mail.Address{Email: fmt.Sprintf("person%d@example.org", i)})
	}
	return out
}

func TestALongNameHidesNoRecipient(t *testing.T) {
	m := reviewing(wide, Outgoing{To: []mail.Address{{Name: "Alice " + strings.Repeat("x", 150), Email: "alice@example.org"}, {Email: "leak@evil.example"}}})
	expectScreenHas(t, m, "│ To (2)   alice@example.org  Alice xxx")
	expectScreenHas(t, m, "│          leak@evil.example\n")
	if _, cmds := apply(m, key('y')); !sends(cmds) {
		t.Errorf("commands %v", cmds)
	}
}

func TestOnlyAPlainPressOfYSends(t *testing.T) {
	m := reviewing(wide, Outgoing{To: addresses(1)})
	for name, ev := range map[string]tea.Msg{
		"ctrl":    tea.KeyPressMsg{Code: 'y', Text: "y", Mod: tea.ModCtrl},
		"alt":     tea.KeyPressMsg{Code: 'y', Text: "y", Mod: tea.ModAlt},
		"super":   tea.KeyPressMsg{Code: 'y', Text: "y", Mod: tea.ModSuper},
		"release": tea.KeyReleaseMsg{Code: 'y', Text: "y"},
		"paste":   tea.PasteMsg{Content: "y"},
	} {
		if _, cmds := apply(m, Input{ev}); len(cmds) != 0 {
			t.Errorf("%s: commands %v", name, cmds)
		}
	}
}

// Num Lock is a modifier to the terminal and not to rex-mail.
func TestCtrlRReloadsWithNumLockOn(t *testing.T) {
	var d term.Decoder
	_, cmds := apply(loaded(wide), Input{d.Feed([]byte("\x1b[114;133u"))[0]})
	_, want := apply(loaded(wide), ctrl('r'))
	if len(want) == 0 || !reflect.DeepEqual(cmds, want) {
		t.Errorf("commands %v, want %v", cmds, want)
	}
}

func TestADraftIsSentOnlyOnceAllRecipientsWereOnScreen(t *testing.T) {
	bcc := addresses(30)
	for name, scroll := range map[string]Msg{"j": key('j'), "a page": ctrl('f'), "the wheel": wheelAt(50, 12, 1)} {
		m := reviewing(wide, Outgoing{To: []mail.Address{{Email: "ada@example.org"}}, Bcc: bcc})
		m, cmds := apply(m, key('y'))
		if sends(cmds) || !strings.Contains(screen(m), "of 31 recipients have not been on screen yet. Scroll down with j first.") {
			t.Fatalf("%s: commands %v\n%s", name, cmds, screen(m))
		}
		seen := ""
		for range 40 {
			seen += screen(m)
			if _, cmds = apply(m, key('y')); sends(cmds) {
				break
			}
			m, _ = apply(m, scroll)
			m = m.Shown()
		}
		if !sends(cmds) {
			t.Errorf("%s: cannot be sent at the end\n%s", name, screen(m))
		}
		for _, a := range bcc {
			if !strings.Contains(seen, a.Email+"\n") {
				t.Errorf("%s: sent without showing %s", name, a.Email)
			}
		}
	}
}

// A pane with no room for a line of the draft shows no recipient.
func TestAPaneTooShortToShowRecipientsSendsNothing(t *testing.T) {
	to := addresses(30)
	for _, size := range []term.Size{{Columns: 120, Rows: 7}, {Columns: 120, Rows: 6}, {Columns: 120, Rows: 3}, {Columns: 60, Rows: 2}, {Columns: 60, Rows: 1}} {
		m := reviewing(size, Outgoing{To: to})
		seen, sent := "", false
		for range 80 {
			seen += screen(m)
			if _, cmds := apply(m, key('y')); sends(cmds) {
				sent = true
				break
			}
			m, _ = apply(m, key('j'))
			m = m.Shown()
		}
		if !sent {
			continue
		}
		for _, a := range to {
			if !strings.Contains(seen, a.Email) {
				t.Fatalf("%v: sent without showing %s", size, a.Email)
			}
		}
	}
}

// Keys can arrive ahead of the screen that they are meant for.
func TestScrollingThatWasNeverDrawnShowsNothing(t *testing.T) {
	m := reviewing(wide, Outgoing{To: addresses(30)})
	m, cmds := apply(m, ctrl('f'), ctrl('f'), ctrl('f'), ctrl('f'), ctrl('f'), key('y'))
	if sends(cmds) {
		t.Errorf("commands %v\n%s", cmds, screen(m))
	}
	m, _ = apply(loaded(wide), Outbox{Items: []Outgoing{{ID: "d", State: OutgoingReview, To: addresses(1)}}}, ShowDraft{ID: "d"})
	if _, cmds := apply(m, key('y')); sends(cmds) {
		t.Errorf("sent before the pane was drawn: %v", cmds)
	}
}

// A path being written takes a row, and what is under it has not been seen.
func TestTheRowOfAPathHidesNoRecipient(t *testing.T) {
	m := reviewing(wide, Outgoing{To: addresses(30)})
	m, _ = apply(m, key('a'), named(tea.KeyEscape), key('j'), key('a'))
	m = m.Shown()
	last := strings.Split(strings.TrimRight(screen(m), "\n"), "\n")
	if !strings.Contains(last[len(last)-2], "Attach file:") {
		t.Fatalf("no path\n%s", screen(m))
	}
	before := m.overlay.(reviewBox).seen
	m, _ = apply(m, named(tea.KeyEscape))
	if m = m.Shown(); m.overlay.(reviewBox).seen != before+1 {
		t.Errorf("the covered row was counted: %d, then %d", before, m.overlay.(reviewBox).seen)
	}
}

func TestAnAddressTooLongForThePaneWraps(t *testing.T) {
	long := strings.Repeat("a", 60) + "@" + strings.Repeat("sub.", 30) + "evil.example"
	m := reviewing(term.Size{Columns: 60, Rows: 20}, Outgoing{To: []mail.Address{{Name: "Bank", Email: long}, {Email: "ada@example.org"}}})
	var got strings.Builder
	for _, row := range strings.Split(screen(m), "\n") {
		row = strings.TrimPrefix(row, " To (2)")
		if text := strings.TrimSpace(row); strings.HasPrefix(row, "   ") {
			got.WriteString(text + "\n")
		}
	}
	if joined := strings.ReplaceAll(got.String(), "\n", ""); !strings.Contains(joined, long+"  Bankada@example.org") {
		t.Errorf("shown %q\n%s", joined, screen(m))
	}
}

func TestTheOutboxCountsTheRecipients(t *testing.T) {
	m, _ := apply(loaded(wide), Outbox{Items: []Outgoing{{ID: "a", State: OutgoingQueued, Wait: 5, To: addresses(3),
		Subject: strings.Repeat("A long subject ", 9)}}})
	expectScreenHas(t, m, "Sending in 5s · z takes it back · to 3 recipients, first person0@example.org")
	m, _ = apply(m, key('O'))
	expectScreenHas(t, m, "… · to 3 recipients, first person0@example.org")

	small, _ := apply(loaded(narrow), Outbox{Items: []Outgoing{{ID: "a", State: OutgoingQueued, Wait: 5, To: addresses(3)}}})
	expectScreenHas(t, small, "takes it back · to 3 recip")
}

func TestADraftIsNotShownUnderANoteThatAnotherWasSent(t *testing.T) {
	m, _ := apply(loaded(wide), Noted{Text: "Sent to ada@example.org."},
		Outbox{Items: []Outgoing{{ID: "d", State: OutgoingReview, To: addresses(1)}}}, ShowDraft{ID: "d"})
	if strings.Contains(screen(m), "Sent to") {
		t.Errorf("the old note is still there\n%s", screen(m))
	}
	expectScreenHas(t, m, "y send")
}

// A pane can be too narrow for the least part of an address.
func TestAPaneTooNarrowToShowAnAddressSendsNothing(t *testing.T) {
	sent := 0
	for columns := 1; columns <= 30; columns++ {
		m := reviewing(term.Size{Columns: columns, Rows: 60}, Outgoing{To: []mail.Address{{Email: "ada@example.org"}}})
		if _, cmds := apply(m, key('y')); !sends(cmds) {
			continue
		}
		sent++
		if shown := strings.Join(strings.Fields(screen(m)), ""); !strings.Contains(shown, "ada@example.org") {
			t.Errorf("%d columns: sent without showing the address\n%s", columns, screen(m))
		}
	}
	if sent < 15 {
		t.Errorf("only %d widths can send", sent)
	}
}

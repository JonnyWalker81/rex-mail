package ui

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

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
	m, cmds := apply(m, Resized{Size: size}, FoldersLoaded{Folders: folders})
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

func key(r rune) Msg       { return Input{pressed(r)} }
func named(c rune) Msg     { return Input{tea.KeyPressMsg{Code: c}} }
func ctrl(r rune) Msg      { return Input{tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl}} }
func clickAt(x, y int) Msg { return Input{tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}} }
func wheelAt(x, y, dy int) Msg {
	button := tea.MouseWheelDown
	if dy < 0 {
		button = tea.MouseWheelUp
	}
	return Input{tea.MouseWheelMsg{X: x, Y: y, Button: button}}
}

// pressed is the press of a key that types r, as the decoder reports it.
func pressed(r rune) tea.KeyPressMsg {
	k := tea.KeyPressMsg{Code: unicode.ToLower(r), Text: string(r)}
	if unicode.IsUpper(r) {
		k.ShiftedCode, k.Mod = r, tea.ModShift
	}
	return k
}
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

// notLater is cmds but for the delays.
func notLater(cmds []Cmd) []Cmd {
	return slices.DeleteFunc(slices.Clone(cmds), func(c Cmd) bool { _, later := c.(After); return later })
}

// expectCmds compares the commands but for the delays that follow a
// selection, which the preview tests look at.
func expectCmds(t *testing.T, got []Cmd, want ...Cmd) {
	t.Helper()
	got = notLater(got)
	if len(got) == 0 {
		got = nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands %#v, want %#v", got, want)
	}
}

func expectScreenHas(t *testing.T, m Model, want string) {
	t.Helper()
	if !strings.Contains(screen(m), want) {
		t.Errorf("%q is not on screen\n%s", want, screen(m))
	}
}

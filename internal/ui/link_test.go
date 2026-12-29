package ui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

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
			if cell := s.Cell(x, y); cell.Style.Attrs&uv.AttrReverse != 0 {
				out.WriteString(cell.Content)
			}
		}
	}
	return out.String()
}

func TestTheLinkCursor(t *testing.T) {
	size := term.Size{Columns: 60, Rows: 10}
	tab, back := named(tea.KeyTab), Input{tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}}
	m, _ := apply(loaded(size), named(tea.KeyEnter))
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

	m, cmds := apply(m, named(tea.KeyEnter))
	expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
	expectLine(t, m, 9, "Opening https://evil.example.net/login")
	// The note is over the warning, which comes back before the link opens again.
	m, cmds = apply(m, key('o'))
	expectCmds(t, cmds)
	expectLine(t, m, 9, "→ https://evil.example.net/login")
	_, cmds = apply(m, key('o'))
	expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
	_, cmds = apply(m, key('y'))
	expectCmds(t, cmds, Copy{Text: "https://evil.example.net/login"})

	m, _ = apply(m, Opened{URL: "https://evil.example.net/login", Err: errors.New("no app client is connected")})
	expectLine(t, m, 9, "Could not open the link: no app client is connected")
}

func TestALinkedImageCanBeFocusedAndClicked(t *testing.T) {
	m, _ := apply(loaded(wide), named(tea.KeyEnter))
	m = opened(m, "3", render.Mail{HTML: `<a href="https://example.org/photos"><img src="cid:a" width="32" height="48"></a>`, Inline: pictured.Inline})
	focused, _ := apply(m, named(tea.KeyTab))
	expectLine(t, focused, 15, "→ https://example.org/photos")
	_, cmds := apply(m, clickAt(23+1+3, 12))
	expectCmds(t, cmds, OpenLink{URL: "https://example.org/photos"})
}

func TestAClickOnALinkOpensIt(t *testing.T) {
	m, _ := apply(loaded(wide), named(tea.KeyEnter))
	m = opened(m, "3", plainMail("See https://example.org/a today."))
	// The text starts under two lines of header; the link is its fifth cell on.
	m, cmds := apply(m, key('h'), clickAt(23+1+4, 10))
	expectCmds(t, cmds, OpenLink{URL: "https://example.org/a"})
	expectLine(t, m, 10, "See https://example.org/a today.")
	_, cmds = apply(m, clickAt(23+1+1, 10))
	expectCmds(t, cmds)
}

func TestTabChangesPaneWithoutLinks(t *testing.T) {
	m, _ := apply(loaded(wide), named(tea.KeyEnter))
	m = opened(m, "3", plainMail("Nothing to follow."))
	m, cmds := apply(m, named(tea.KeyTab), key('j'))
	expectCmds(t, cmds, LoadFolder{ID: "ar", Limit: 50, Gen: 2}, Watch{Folder: "ar"})
}

func TestAShortenedAddressKeepsItsHost(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 30, Rows: 10}), named(tea.KeyEnter))
	m = opened(m, "3", plainMail("https://bank.example.org.a-very-long-name.evil.example.net/login"))
	m, _ = apply(m, named(tea.KeyTab))
	expectLine(t, m, 9, "….a-very-long-name.evil.example.net"[len("….a-very-long-name."):])
}

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	goimap "github.com/emersion/go-imap/v2"

	"rex-mail/internal/devimap"
	"rex-mail/internal/ui"
)

func TestHostileNamesInTheListsAreCleaned(t *testing.T) {
	// A reordering mark, an invisible joiner that stays with the letter before
	// it, and a placeholder behind a prepended mark.
	const hostile = "\u202Egpj.\u034F\u200B\u0600\U0010EEEE"
	s, err := devimap.New("127.0.0.1:0", devimap.Options{Folders: []devimap.Folder{{Name: "INBOX"}, {Name: "Lists" + hostile + "end"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	configFile := filepath.Join(t.TempDir(), "config.toml")
	if err := s.WriteConfig(configFile); err != nil {
		t.Fatal(err)
	}
	message := "From: \"Ann" + hostile + "end\" <ann@example.org>\r\nSubject: Sub" + hostile + "ject" +
		strings.Repeat("\u0301", 5000) + "\r\n\r\nHello.\r\n"
	if _, err := s.User.Append("INBOX", strings.NewReader(message), &goimap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}

	a := open(configFile, "")
	a.await(t, "Ann", "Sub", "Lists")
	screen := ui.View(a.model, a.app.size)
	for y := range screen.Size().Rows {
		for x := range screen.Size().Columns {
			g := screen.Cell(x, y).Grapheme
			if strings.ContainsFunc(g, func(r rune) bool {
				return unicode.Is(unicode.Bidi_Control, r) || r == '\u034F' || r == '\u200B' || r == '\U0010EEEE'
			}) || utf8.RuneCountInString(g) > 40 {
				t.Errorf("cell %d,%d holds %d runes starting %+.40q", x, y, utf8.RuneCountInString(g), g)
			}
		}
	}
}

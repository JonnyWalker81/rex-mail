package main

import (
	"strings"
	"testing"
	"time"

	"rex-mail/internal/rexplugin"
)

// testApp runs an app the way the plugin does: one goroutine, this one, for its
// methods and its posted functions.
type testApp struct {
	*app
	posted chan func()
}

func newTestApp() testApp {
	posted := make(chan func(), 16)
	return testApp{app: newApp(func(f func()) { posted <- f }, fakeMail()), posted: posted}
}

// await runs posted functions until what has been written contains want.
func (a testApp) await(t *testing.T, want string) {
	t.Helper()
	written := ""
	for {
		written += string(a.Render())
		if strings.Contains(written, want) {
			return
		}
		select {
		case f := <-a.posted:
			f()
		case <-time.After(5 * time.Second):
			t.Fatalf("never wrote %q; wrote %q", want, written)
		}
	}
}

func TestOpenAMessageFromTheTerminal(t *testing.T) {
	a := newTestApp()
	a.Resize(rexplugin.Size{Columns: 120, Rows: 30})
	a.await(t, "The design notes are online")

	a.Input([]byte("j\r"))
	// The second message's text, with its link as a terminal hyperlink.
	a.await(t, "\x1b]8;;https://example.com/rex-mail/design\x1b\\")
}

func TestANewTerminalIsPaintedInFull(t *testing.T) {
	a := newTestApp()
	size := rexplugin.Size{Columns: 120, Rows: 30}
	a.Resize(size)
	a.await(t, "Minutes from Tuesday")
	a.Resize(size) // the same size on a new stream
	if got := string(a.Render()); !strings.Contains(got, "\x1b[2J") || !strings.Contains(got, "Minutes from Tuesday") {
		t.Errorf("repaint is %q", got)
	}
}

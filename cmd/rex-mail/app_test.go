package main

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"rex-mail/internal/rexplugin"
)

func TestInboxPictureFitsTheScreen(t *testing.T) {
	for _, tt := range []struct {
		columns, rows, cells int
	}{
		{80, 24, 16 * 4},
		{10, 24, 10 * 4},
		{80, 8, 16 * 2}, // two rows are left below the text
		{80, 5, 0},
	} {
		a := &app{info: rexplugin.BlockInfo{Flavor: "inbox"}}
		a.Resize(rexplugin.Size{Columns: tt.columns, Rows: tt.rows})
		if got := strings.Count(string(a.Render()), "\U0010EEEE"); got != tt.cells {
			t.Errorf("%dx%d: %d picture cells, want %d", tt.columns, tt.rows, got, tt.cells)
		}
	}
}

func TestOnlyGraphicsRepliesAreLogged(t *testing.T) {
	var logs bytes.Buffer
	a := &app{log: log.New(&logs, "", 0)}
	a.Input([]byte("typed secret"))
	a.Input([]byte("\x1b_Gi=1;EINVAL: invalid data\x1b\\"))
	if got := logs.String(); !strings.Contains(got, "i=1;EINVAL") || strings.Contains(got, "secret") {
		t.Errorf("log is %q", got)
	}
}

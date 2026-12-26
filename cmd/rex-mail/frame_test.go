package main

import (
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
		screen := rexplugin.Screen{Flavor: "inbox", Size: rexplugin.Size{Columns: tt.columns, Rows: tt.rows}}
		if got := strings.Count(string(inboxFrame(screen)), "\U0010EEEE"); got != tt.cells {
			t.Errorf("%dx%d: %d picture cells, want %d", tt.columns, tt.rows, got, tt.cells)
		}
	}
}

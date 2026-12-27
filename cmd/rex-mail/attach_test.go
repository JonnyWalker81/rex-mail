package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rex-mail/internal/devsmtp"
)

func TestAttachesAndRemovesFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for name, size := range map[string]int{"notes.txt": 10, "big.bin": 2 << 20} {
		if err := os.WriteFile(filepath.Join(home, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := writer(t, "max_attachment_mb = 1\n"+now+appends("See attached."), devsmtp.Options{}).start(t).reviewed(t)
	for path, refusal := range map[string]string{
		"~/missing": "no such file",
		home:        "not a file",
		"notes.txt": "write the whole path",
		"~/big.bin": "larger than the 1 MB",
	} {
		w.press("a" + path + "\r")
		w.await(t, refusal)
	}
	w.press("a~/notes.txt\r")
	w.await(t, "📎 notes.txt  10 B")
	w.press("a" + filepath.Join(home, "notes.txt") + "\r")
	w.until(t, "attached twice", func() bool { return len(w.drafts()[0].Attachments) == 2 })
	w.press("x")
	w.until(t, "removed one", func() bool { return len(w.drafts()[0].Attachments) == 1 })
	w.press("y")
	if data := string(w.delivered(t).Data); strings.Count(data, "filename=notes.txt") != 1 {
		t.Errorf("sent:\n%s", data)
	}
}

func TestAForwardKeepsTheAttachments(t *testing.T) {
	w := writer(t, now+`["/bin/sh", "-c", "sed 's/^To:.*/To: you@example.org/' \"$0\" >\"$0.new\" && mv \"$0.new\" \"$0\""]`, devsmtp.Options{}).start(t)
	w.press("jjjj")
	w.await(t, "Your invoice is attached.")
	w.press("F")
	w.await(t, "Review · dev", "invoice-2026-12.pdf", "bersicht.csv")
	w.press("y")
	data := string(w.delivered(t).Data)
	if !strings.Contains(data, "invoice-2026-12.pdf") || !strings.Contains(data, "text/csv") {
		t.Errorf("sent:\n%s", data)
	}
}

// The draft's own Attach line reads ~ as the pane does.
func TestAttachesAFileOfTheHomeDirectoryNamedInTheDraft(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "notes.txt"), []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := writer(t, now+`["/bin/sh", "-c", "sed 's/^Subject:/Attach: ~\\/notes.txt\\nSubject:/' \"$0\" >\"$0.new\" && mv \"$0.new\" \"$0\""]`, devsmtp.Options{}).start(t).reviewed(t)
	w.await(t, "📎 notes.txt  10 B")
	w.press("y")
	if data := string(w.delivered(t).Data); !strings.Contains(data, "filename=notes.txt") {
		t.Errorf("sent:\n%s", data)
	}
}

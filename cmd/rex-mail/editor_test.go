package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The editor's script asks a login shell for its environment. A profile that
// leaves a program running, or never ends, must hold up neither the editor nor
// the end of the pipe that says the editor is done.
func TestAProfileCannotHoldUpTheEditor(t *testing.T) {
	for name, profile := range map[string]string{
		"leaves a program with the output": "sleep 30 &\n/usr/bin/env",
		"leaves a program without it":      "sleep 30 >/dev/null 2>&1 </dev/null &\n/usr/bin/env",
		"never ends":                       "sleep 30",
		"sets the editor":                  "echo VISUAL=/usr/bin/true",
	} {
		dir := t.TempDir()
		shell, draft, pipe := filepath.Join(dir, "shell"), filepath.Join(dir, "draft.txt"), filepath.Join(dir, "editor.pipe")
		if err := os.WriteFile(shell, []byte("#!/bin/sh\n"+profile+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(draft, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(pipe, 0o600); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- awaitEditor(pipe, true) }()

		args := []string{"-c", editorShell, "rex-mail-editor", draft, pipe}
		if name != "sets the editor" {
			args = append(args, "/usr/bin/true")
		}
		cmd := exec.Command("/bin/sh", args...)
		cmd.Env = []string{"SHELL=" + shell, "PATH=/usr/bin:/bin"}
		started := time.Now()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("%s: the pipe did not end with the editor", name)
		}
		if took := time.Since(started); took > 9*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, "*.env")); len(left) != 0 {
			t.Errorf("%s: left %s", name, strings.Join(left, " "))
		}
	}
}

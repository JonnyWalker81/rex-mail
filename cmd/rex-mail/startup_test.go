package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Some terminal libraries ask tmux for its colours as soon as they are loaded,
// and wait for it.
func TestNoOtherProgramRunsAtTheStart(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	writeProgram(t, filepath.Join(dir, "tmux"), "#!/bin/sh\n: >"+ran+"\n")
	cmd := exec.Command(os.Args[0], "--version")
	cmd.Env = []string{asCommand + "=1", "PATH=" + dir, "HOME=" + dir, "TMUX=/x,1,0", "TERM=screen-256color", "TTY_FORCE=1"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("tmux was run")
	}
}

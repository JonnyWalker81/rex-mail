package main

import (
	"errors"
	"testing"
)

func TestRexIsFoundWithoutItOnThePath(t *testing.T) {
	missing := func(string) (string, error) { return "", errors.New("not found") }
	onPath := func(string) (string, error) { return "/on/path/rex", nil }
	server := func() string { return "/Applications/Rex Server.app/Contents/MacOS/rex" }
	shell := func() string { return "/bin/zsh" }
	only := func(paths ...string) func(string) bool {
		return func(path string) bool {
			for _, p := range paths {
				if p == path {
					return true
				}
			}
			return false
		}
	}
	for name, tt := range map[string]struct {
		named    string
		lookPath func(string) (string, error)
		parent   func() string
		usable   func(string) bool
		want     string
	}{
		"named":             {"/opt/rex", onPath, server, only("/opt/rex"), "/opt/rex"},
		"named but missing": {"/opt/rex", onPath, server, only(), ""},
		"named relative":    {"rex", onPath, server, only("rex"), ""},
		"on the path":       {"", onPath, server, only(), "/on/path/rex"},
		"the server":        {"", missing, server, only("/Applications/Rex Server.app/Contents/MacOS/rex", "/home/me/.local/bin/rex"), "/Applications/Rex Server.app/Contents/MacOS/rex"},
		"another parent":    {"", missing, shell, only("/bin/zsh", "/home/me/.local/bin/rex"), "/home/me/.local/bin/rex"},
		"nowhere":           {"", missing, shell, only("/bin/zsh"), ""},
	} {
		got, err := findRex(tt.named, tt.lookPath, tt.parent, "/home/me", tt.usable)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%s: found %q, %v, want %q", name, got, err, tt.want)
		}
	}
}

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListsTheAccountsWithoutTheirSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	ran := filepath.Join(t.TempDir(), "ran")
	accounts := `
version = 1

[[account]]
name = "personal"
provider = "gmail"
email = "ada@example.com"
password.command = ["sh", "-c", "touch '` + ran + `'; echo hunter2"]

[[account]]
name = "work"
email = "ada@example.org"
imap = { host = "imap.example.org", username = "secret-login" }
password.command = ["echo", "s3cret"]
`
	if err := os.WriteFile(path, []byte(accounts), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--list-accounts", "--json", "--config", path},
			`[{"name":"personal","email":"ada@example.com"},{"name":"work","email":"ada@example.org"}]` + "\n"},
		{[]string{"--list-accounts", "--config", path}, "personal\tada@example.com\nwork\tada@example.org\n"},
		{[]string{"--version"}, "rex-mail " + version + "\n"},
	} {
		var stdout, stderr strings.Builder
		if done, status := command(tt.args, &stdout, &stderr); !done || status != 0 || stdout.String() != tt.want {
			t.Errorf("%v: done %v, status %d, printed %q and %q, want %q", tt.args, done, status, &stdout, &stderr, tt.want)
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the password command was run")
	}
}

func TestAConfigFileThatCannotBeReadFails(t *testing.T) {
	var stdout, stderr strings.Builder
	done, status := command([]string{"--list-accounts", "--config", "/nowhere/config.toml"}, &stdout, &stderr)
	if !done || status != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "/nowhere/config.toml") {
		t.Errorf("done %v, status %d, printed %q and %q", done, status, &stdout, &stderr)
	}
}

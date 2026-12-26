package examples_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"rex-mail/examples"
	"rex-mail/internal/config"
	_ "rex-mail/internal/testumask"
)

func load(t *testing.T, content []byte) ([]config.Account, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return config.Load(path)
}

func TestAsWrittenOnlyTheVersionIsSet(t *testing.T) {
	for _, line := range strings.Split(string(examples.Config), "\n") {
		if line != "" && line != "version = 1" && !strings.HasPrefix(line, "#") {
			t.Errorf("not a comment: %q", line)
		}
	}
	if _, err := load(t, examples.Config); err == nil || !strings.Contains(err.Error(), "no [[account]] entries") {
		t.Errorf("err = %v", err)
	}
}

// Uncommented as the file says to, both accounts load.
func TestUncommented(t *testing.T) {
	accounts, err := load(t, regexp.MustCompile(`(?m)^#(\S)`).ReplaceAll(examples.Config, []byte("$1")))
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 {
		t.Fatalf("accounts = %+v", accounts)
	}
	gmail, other := accounts[0], accounts[1]
	if gmail.Provider != config.Gmail || gmail.Secret.Kind() != "keychain" || len(gmail.Folders.Aliases) != 3 {
		t.Errorf("gmail: %+v", gmail)
	}
	if other.Addr() != "imap.example.org:993" || other.Secret.Kind() != "command" || len(other.Folders.Roles) != 2 {
		t.Errorf("generic: %+v", other)
	}
}

package config_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/config"
)

func load(t *testing.T, content string) ([]config.Account, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounts.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.Load(path)
}

const minimal = `[[account]]
name = "work"
email = "me@example.org"
host = "imap.example.org"
password-cmd = "echo pw"
`

func TestDefaults(t *testing.T) {
	accounts, err := load(t, minimal)
	if err != nil {
		t.Fatal(err)
	}
	a := accounts[0]
	if a.Addr() != "imap.example.org:993" || a.Username != "me@example.org" || a.Security != config.TLS {
		t.Errorf("got addr %q, username %q, security %d", a.Addr(), a.Username, a.Security)
	}
}

func TestExplicitValues(t *testing.T) {
	accounts, err := load(t, minimal+`port = 143
username = "me"
security = "starttls"
folders = ["INBOX", "Sent"]
`)
	if err != nil {
		t.Fatal(err)
	}
	a := accounts[0]
	if a.Addr() != "imap.example.org:143" || a.Username != "me" || a.Security != config.StartTLS || !slices.Equal(a.Folders, []string{"INBOX", "Sent"}) {
		t.Errorf("got %+v", a)
	}
}

func TestGmailProvider(t *testing.T) {
	accounts, err := load(t, `[[account]]
name = "personal"
provider = "gmail"
email = "me@gmail.com"
password-cmd = "echo pw"
`)
	if err != nil {
		t.Fatal(err)
	}
	if got := accounts[0].Addr(); got != "imap.gmail.com:993" {
		t.Errorf("addr = %q", got)
	}
}

func TestRejects(t *testing.T) {
	without := func(key string) string {
		var kept []string
		for _, line := range strings.Split(minimal, "\n") {
			if !strings.HasPrefix(line, key+" ") {
				kept = append(kept, line)
			}
		}
		return strings.Join(kept, "\n")
	}
	for name, tt := range map[string]struct {
		content string
		want    []string
	}{
		"unknown account key":  {minimal + "passwrod = \"x\"\n", []string{"line 6", "passwrod"}},
		"unknown in second":    {minimal + minimal + "colour = 1\n", []string{"line 11", "colour"}},
		"unknown top key":      {"verbose = true\n" + minimal, []string{"line 1", "verbose"}},
		"unknown table":        {minimal + "\n[settings]\nx = 1\n", []string{"line 7", "settings"}},
		"no name":              {without("name"), []string{`missing "name"`}},
		"no email":             {without("email"), []string{`missing "email"`}},
		"no host":              {without("host"), []string{`missing "host"`}},
		"no password-cmd":      {without("password-cmd"), []string{`missing "password-cmd"`}},
		"no accounts":          {"", []string{"no [[account]]"}},
		"duplicate name":       {minimal + minimal, []string{"used twice"}},
		"provider":             {minimal + "provider = \"yahoo\"\n", []string{"yahoo"}},
		"port":                 {minimal + "port = 70000\n", []string{"70000"}},
		"port zero":            {minimal + "port = 0\n", []string{"port 0"}},
		"security":             {minimal + "security = \"ssl\"\n", []string{"ssl"}},
		"insecure remote host": {minimal + "security = \"insecure\"\n", []string{"localhost"}},
		"syntax":               {minimal + "port = \n", []string{"line 6"}},
	} {
		accounts, err := load(t, tt.content)
		if err == nil {
			t.Errorf("%s: accepted: %+v", name, accounts)
			continue
		}
		for _, want := range tt.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q does not mention %q", name, err, want)
			}
		}
	}
}

func account(t *testing.T, passwordCmd string) config.Account {
	t.Helper()
	accounts, err := load(t, fmt.Sprintf(`[[account]]
name = "work"
email = "me@example.org"
host = "localhost"
password-cmd = %q
`, passwordCmd))
	if err != nil {
		t.Fatal(err)
	}
	return accounts[0]
}

func TestPasswordIsFirstLineOfOutput(t *testing.T) {
	for cmd, want := range map[string]string{
		"echo hunter2":                "hunter2",
		"printf 'hunter2\\r\\nurl'":   "hunter2",
		"printf ' two words '":        " two words ",
		"echo hunter2; echo metadata": "hunter2",
		"printf hunter2 | cat":        "hunter2",
		"echo hunter2; sleep 5 &":     "hunter2",
	} {
		password, err := account(t, cmd).Password(context.Background())
		if err != nil {
			t.Errorf("%s: %v", cmd, err)
		} else if got := password.Reveal(); got != want {
			t.Errorf("%s: password %q, want %q", cmd, got, want)
		}
	}
}

func TestPasswordCommandFailureHidesOutput(t *testing.T) {
	for _, cmd := range []string{
		"echo s3cret; echo s3cret >&2; exit 3",
		"echo; echo s3cret",
		"true",
	} {
		_, err := account(t, cmd).Password(context.Background())
		if err == nil {
			t.Errorf("%s: no error", cmd)
			continue
		}
		if msg := err.Error(); !strings.Contains(msg, `"work"`) || strings.Contains(msg, "s3cret") {
			t.Errorf("%s: error %q", cmd, msg)
		}
	}
}

func TestPasswordCommandStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := account(t, "sleep 30; echo pw").Password(ctx)
	if err == nil || time.Since(start) > 10*time.Second {
		t.Errorf("err = %v after %v", err, time.Since(start))
	}
}

func TestPasswordNeverPrints(t *testing.T) {
	password, err := account(t, "echo s3cret").Password(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	type holder struct {
		Public config.Password
		hidden config.Password
	}
	h := holder{password, password}
	encoded, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	printed := string(encoded)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x"} {
		printed += fmt.Sprintf(verb, password) + fmt.Sprintf(verb, h) + fmt.Sprintf(verb, &h)
	}
	for _, leak := range []string{"s3cret", "733363726574"} {
		if strings.Contains(printed, leak) {
			t.Errorf("password printed: %s", printed)
		}
	}
}

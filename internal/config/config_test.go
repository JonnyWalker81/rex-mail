package config_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
)

func load(t *testing.T, content string) ([]config.Account, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.Load(path)
}

const minimal = `version = 1
[[account]]
name = "work"
email = "me@example.org"
imap = { host = "imap.example.org" }
password.env = "PW"
`

func only(t *testing.T, content string) config.Account {
	t.Helper()
	accounts, err := load(t, content)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 1 {
		t.Fatalf("accounts = %+v", accounts)
	}
	return accounts[0]
}

func TestDefaults(t *testing.T) {
	got := only(t, minimal)
	want := config.Account{
		Name: "work", Email: "me@example.org", Provider: config.Generic,
		From:   mail.Address{Email: "me@example.org"},
		Server: config.Server{Host: "imap.example.org", Port: 993, Username: "me@example.org", Security: config.TLS},
		Secret: config.Env("PW"), NewMail: config.NotifyMark,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestEveryServerKey(t *testing.T) {
	got := only(t, `version = 1
[[account]]
name = "work"
email = "me@example.org"
display-name = "Me Example"
provider = "generic"
password.keychain = { service = "mail", account = "me" }
smtp-password.command = ["pass", "show", "smtp"]

[account.imap]
host = "imap.example.org"
port = 143
security = "starttls"
username = "me"

[account.smtp]
host = "smtp.example.org"
security = "starttls"
`)
	if got.DisplayName != "Me Example" || got.Addr() != "imap.example.org:143" || got.Username != "me" || got.Security != config.StartTLS {
		t.Errorf("imap: %+v", got)
	}
	if got.Secret != (config.Keychain{Service: "mail", Account: "me"}) {
		t.Errorf("password: %+v", got.Secret)
	}
	want := &config.SMTP{
		Server: config.Server{Host: "smtp.example.org", Port: 587, Username: "me@example.org", Security: config.StartTLS},
		Secret: config.Command{"pass", "show", "smtp"},
	}
	if !reflect.DeepEqual(got.SMTP, want) {
		t.Errorf("smtp = %+v, want %+v", got.SMTP, want)
	}
}

func TestGmailProvider(t *testing.T) {
	got := only(t, `version = 1
[[account]]
name = "personal"
provider = "gmail"
email = "me@example.com"
password.env = "PW"
smtp = {}
`)
	if got.Addr() != "imap.gmail.com:993" || got.SMTP.Addr() != "smtp.gmail.com:465" {
		t.Errorf("imap %q, smtp %q", got.Addr(), got.SMTP.Addr())
	}
}

func TestDisabledAccountsAreLeftOut(t *testing.T) {
	unfinished := "[[account]]\nname = \"later\"\nenabled = false\n"
	if got := only(t, minimal+unfinished); got.Name != "work" {
		t.Errorf("loaded %q", got.Name)
	}
	if _, err := load(t, "version = 1\n"+unfinished); !errors.Is(err, config.ErrNoneEnabled) {
		t.Errorf("err = %v", err)
	}
}

func TestRejects(t *testing.T) {
	without := func(key string) string {
		var kept []string
		for _, line := range strings.Split(minimal, "\n") {
			if !strings.HasPrefix(line, key) {
				kept = append(kept, line)
			}
		}
		return strings.Join(kept, "\n")
	}
	replace := func(old, new string) string { return strings.Replace(minimal, old, new, 1) }
	second := strings.TrimPrefix(minimal, "version = 1\n")
	password := func(line string) string { return replace(`password.env = "PW"`, line) }
	for name, tt := range map[string]struct {
		content string
		want    []string
	}{
		"unknown account key":    {minimal + "passwrod = \"x\"\n", []string{"line 7", "passwrod"}},
		"an address with a name": {minimal + "addresses = [\"Me <me@example.org>\"]\n", []string{"addresses", "not an email address"}},
		"unknown in second":      {minimal + strings.Replace(second, "work", "home", 1) + "colour = 1\n", []string{"line 12", "colour"}},
		"unknown top key":        {"verbose = true\n" + minimal, []string{"line 1", "verbose"}},
		"unknown table":          {minimal + "\n[settings]\nx = 1\n", []string{"line 8", "settings"}},
		"unknown inline key":     {replace("host =", "hots = 1, host ="), []string{"line 5", "hots"}},
		"unknown subtable key":   {replace("imap = { host = \"imap.example.org\" }\n", "") + "[account.imap]\nhost = \"h\"\nprot = 1\n", []string{"line 8", "prot"}},
		"unknown keychain key":   {password(`password.keychain = { service = "s", acount = "a" }`), []string{"line 6", "acount"}},
		"old password-cmd":       {minimal + "password-cmd = \"echo\"\n", []string{"line 7", "password-cmd"}},
		"no version":             {without("version"), []string{`missing "version"`}},
		"future version":         {replace("version = 1", "version = 2"), []string{"version 2"}},
		"no name":                {without("name"), []string{`missing "name"`}},
		"no email":               {without("email"), []string{`"work"`, `missing "email"`}},
		"no host":                {without("imap"), []string{`"work"`, `missing "imap.host"`}},
		"no password":            {without("password"), []string{`"work"`, `missing "password"`}},
		"no accounts":            {"version = 1\n", []string{"no [[account]]"}},
		"duplicate name":         {minimal + second, []string{"used twice"}},
		"provider":               {minimal + "provider = \"yahoo\"\n", []string{"provider", "yahoo"}},
		"port":                   {replace("host =", "port = 70000, host ="), []string{"imap.port", "70000"}},
		"port zero":              {replace("host =", "port = 0, host ="), []string{"imap.port: 0"}},
		"security":               {replace("host =", `security = "ssl", host =`), []string{"imap.security", "ssl"}},
		"insecure remote host":   {replace("host =", `security = "insecure", host =`), []string{"localhost"}},
		"smtp without host":      {minimal + "smtp = {}\n", []string{`missing "smtp.host"`}},
		"plaintext smtp":         {minimal + "smtp = { host = \"localhost\", security = \"insecure\" }\n", []string{"smtp.security", "only sent encrypted"}},
		"opportunistic smtp":     {minimal + "smtp = { host = \"h\", security = \"opportunistic\" }\n", []string{"smtp.security"}},
		"two smtp passwords":     {minimal + "smtp = { host = \"h\", password = { env = \"A\" } }\nsmtp-password.env = \"B\"\n", []string{"same key"}},
		"bad from":               {minimal + "from = \"nobody\"\n", []string{"from:"}},
		"stray smtp password":    {minimal + "smtp-password.env = \"X\"\n", []string{"without an smtp table"}},
		"two sources":            {minimal + "password.command = [\"x\"]\n", []string{`"work"`, "password", "exactly one"}},
		"no source":              {password("password = {}"), []string{"exactly one"}},
		"half a keychain":        {password(`password.keychain = { service = "s" }`), []string{"password.keychain", "account"}},
		"empty command":          {password(`password.command = []`), []string{"password.command"}},
		"bad smtp source":        {minimal + "smtp = { host = \"h\" }\nsmtp-password.command = []\n", []string{"smtp-password.command"}},
		"syntax":                 {minimal + "provider = \n", []string{"line 7"}},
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

// A secret typed where it does not belong must not come back in the error.
func TestRejectedSecretsAreNotRepeated(t *testing.T) {
	for line, want := range map[string][]string{
		`password = "s3cret"`:                        {`"work"`, "password", "keychain"},
		`smtp = { host = "h", password = "s3cret" }`: {"smtp.password"},
		`smtp-password = "s3cret"`:                   {"smtp-password"},
		`password.command = "echo s3cret"`:           {"password.command", "array", `["pass", "show"`},
		`password = s3cret`:                          {"line 6"},
		`password.env = s3cret`:                      {"line 6"},
		`password.keychain = { service = s3cret }`:   {"line 6"},
	} {
		_, err := load(t, strings.Replace(minimal, `password.env = "PW"`, line, 1))
		if err == nil {
			t.Errorf("%s: accepted", line)
			continue
		}
		msg := err.Error()
		if strings.Contains(msg, "s3cret") {
			t.Errorf("%s: error repeats the secret: %q", line, msg)
		}
		for _, w := range want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: error %q does not mention %q", line, msg, w)
			}
		}
	}
}

func account(t *testing.T, source string) config.Account {
	t.Helper()
	return only(t, strings.Replace(minimal, `password.env = "PW"`, source, 1))
}

// system records what is run, and answers with out and err.
func system(os string, out string, err error, ran *[][]string) config.System {
	return config.System{
		OS: os,
		Run: func(_ context.Context, argv []string) ([]byte, error) {
			*ran = append(*ran, argv)
			return []byte(out), err
		},
		LookPath: func(name string) (string, error) { return "/bin/" + name, nil },
		Getenv:   func(name string) string { return map[string]string{"PW": "from-env"}[name] },
	}
}

func TestEachSourceRunsExactlyItsProgram(t *testing.T) {
	const keychain = `password.keychain = { service = "my mail; rm -rf /", account = "$(me)" }`
	for name, tt := range map[string]struct {
		source, os string
		ran        [][]string
		want       string
	}{
		"macOS keychain": {keychain, "darwin",
			[][]string{{"/usr/bin/security", "find-generic-password", "-s", "my mail; rm -rf /", "-a", "$(me)", "-w"}}, "hunter2"},
		"Secret Service": {keychain, "linux",
			[][]string{{"secret-tool", "lookup", "service", "my mail; rm -rf /", "account", "$(me)"}}, "hunter2"},
		"command": {`password.command = ["pass", "show", "a b|c"]`, "linux", [][]string{{"pass", "show", "a b|c"}}, "hunter2"},
		"env":     {`password.env = "PW"`, "linux", nil, "from-env"},
	} {
		var ran [][]string
		got, err := account(t, tt.source).PasswordFrom(context.Background(), system(tt.os, "hunter2\r\nsecond line\n", nil, &ran))
		if err != nil || got.Reveal() != tt.want || !slices.EqualFunc(ran, tt.ran, slices.Equal) {
			t.Errorf("%s: password %q, err %v, ran %q", name, got.Reveal(), err, ran)
		}
	}
}

func TestPasswordFailuresHideOutput(t *testing.T) {
	missing := system("linux", "", nil, new([][]string))
	missing.LookPath = func(string) (string, error) { return "", errors.New("not found") }
	for name, tt := range map[string]struct {
		source string
		system config.System
		want   string
	}{
		"exit status": {`password.command = ["pass"]`, system("linux", "s3cret", errors.New("exit status 3"), new([][]string)), "exit status 3"},
		"empty line":  {`password.command = ["pass"]`, system("linux", "\ns3cret", nil, new([][]string)), "no password"},
		"unset env":   {`password.env = "NOPE"`, system("linux", "", nil, new([][]string)), "NOPE is not set"},
		"no secret-tool": {`password.keychain = { service = "s", account = "a" }`, missing,
			"needs secret-tool"},
	} {
		_, err := account(t, tt.source).PasswordFrom(context.Background(), tt.system)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if msg := err.Error(); !strings.Contains(msg, `"work": password.`) || !strings.Contains(msg, tt.want) || strings.Contains(msg, "s3cret") {
			t.Errorf("%s: error %q", name, msg)
		}
	}
}

// The real system runs the program itself, so shell syntax is only text.
func TestCommandHasNoShell(t *testing.T) {
	got, err := account(t, `password.command = ["echo", "$HOME; true | cat"]`).Password(context.Background())
	if err != nil || got.Reveal() != "$HOME; true | cat" {
		t.Errorf("password %q, err %v", got.Reveal(), err)
	}
}

func TestCommandStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := account(t, `password.command = ["sh", "-c", "sleep 30; echo pw"]`).Password(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
		t.Errorf("err = %v after %v", err, time.Since(start))
	}
}

func TestPasswordNeverPrints(t *testing.T) {
	password, err := account(t, `password.command = ["echo", "s3cret"]`).Password(context.Background())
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

func TestNotify(t *testing.T) {
	const account = "[[account]]\nname = %q\nemail = \"me@example.org\"\nimap = { host = \"h\" }\npassword.env = \"PW\"\n"
	two := fmt.Sprintf(account, "a") + fmt.Sprintf(account, "b") + "notify = false\n"
	for table, want := range map[string]config.NotifyMode{
		"":                                config.NotifyMark,
		"[notify]\n":                      config.NotifyMark,
		"[notify]\nnew_mail = \"mark\"\n": config.NotifyMark,
		"[notify]\nnew_mail = \"off\"\n":  config.NotifyOff,
	} {
		_, accounts, err := config.Parse([]byte("version = 1\n" + table + two))
		if err != nil {
			t.Fatalf("%q: %v", table, err)
		}
		if accounts[0].NewMail != want || accounts[1].NewMail != config.NotifyOff {
			t.Errorf("%q: %q and %q, want %q and off", table, accounts[0].NewMail, accounts[1].NewMail, want)
		}
	}
	for _, table := range []string{"[notify]\nnew_mail = \"bell\"\n", "[notify]\nnew_mail = \"\"\n", "[notify]\nsound = true\n"} {
		if _, _, err := config.Parse([]byte("version = 1\n" + table + two)); err == nil {
			t.Errorf("%q was accepted", table)
		}
	}
}

func TestHandoffCommand(t *testing.T) {
	put := func(table string) string {
		path := filepath.Join(t.TempDir(), "config.toml")
		file := strings.Replace(minimal, "[[account]]", table+"\n[[account]]", 1)
		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if command, err := config.Handoff(put("")); err != nil || command != nil {
		t.Errorf("without a table: %v, %v", command, err)
	}
	command, err := config.Handoff(put("[handoff]\ncommand = [\"claude\", \"-p\"]\n"))
	if err != nil || !slices.Equal(command, config.Command{"claude", "-p"}) {
		t.Errorf("command %v, %v", command, err)
	}
	for _, table := range []string{"[handoff]\n", "[handoff]\ncommand = []\n", "[handoff]\ncommand = [\"\"]\n"} {
		if _, err := config.Handoff(put(table)); err == nil {
			t.Errorf("%q is accepted", table)
		}
	}
}

func TestOwnAddresses(t *testing.T) {
	got := only(t, minimal+"from = \"ada@example.org\"\naddresses = [\"old@example.org\"]\n")
	if want := []string{"me@example.org", "ada@example.org", "old@example.org"}; !slices.Equal(got.Own(), want) {
		t.Errorf("own %v, want %v", got.Own(), want)
	}
}

func TestSendingKeys(t *testing.T) {
	got := only(t, minimal+`from = "Ada Lovelace <ada@example.org>"
smtp = { host = "smtp.example.org", password = { env = "SEND_PW" } }
`)
	if got.From != (mail.Address{Name: "Ada Lovelace", Email: "ada@example.org"}) || got.Email != "me@example.org" ||
		got.SMTP.Addr() != "smtp.example.org:465" || got.SMTP.Secret != config.Env("SEND_PW") {
		t.Errorf("from %+v, smtp %+v", got.From, got.SMTP)
	}
	t.Setenv("PW", "imap-secret")
	t.Setenv("SEND_PW", "smtp-secret")
	for content, want := range map[string]string{
		minimal + "smtp = { host = \"h\", password = { env = \"SEND_PW\" } }\n": "smtp-secret",
		minimal + "smtp = { host = \"h\" }\n":                                   "imap-secret",
	} {
		password, err := only(t, content).SMTPPassword(context.Background())
		if err != nil || password.Reveal() != want {
			t.Errorf("password %q, %v, want %q", password.Reveal(), err, want)
		}
	}
	// A file without an smtp table loads, sends as the account, and cannot send.
	plain := only(t, strings.Replace(minimal, "email", "display-name = \"Me\"\nemail", 1))
	if plain.SMTP != nil || plain.From != (mail.Address{Name: "Me", Email: "me@example.org"}) {
		t.Errorf("from %+v, smtp %+v", plain.From, plain.SMTP)
	}
}

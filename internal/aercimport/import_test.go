package aercimport_test

import (
	"errors"
	"flag"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/aercimport"
	"rex-mail/internal/config"
	"rex-mail/internal/mail"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// files serves testdata in place of ~/.config/aerc.
func files(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join("testdata", path.Base(name)))
}

// convert imports a fixture and returns what was rendered and what was noted.
func convert(t *testing.T, fixture string) (config.File, string, []aercimport.Note) {
	t.Helper()
	data, err := files(fixture + ".conf")
	if err != nil {
		t.Fatal(err)
	}
	file, notes, err := aercimport.Import(data, files)
	if err != nil {
		t.Fatal(err)
	}
	return file, string(aercimport.Render(file, notes)), notes
}

func lines(notes []aercimport.Note) string {
	var b strings.Builder
	for _, n := range notes {
		b.WriteString(n.String() + "\n")
	}
	return b.String()
}

func TestGolden(t *testing.T) {
	for _, fixture := range []string{"four", "passwords", "unsupported", "outgoing"} {
		t.Run(fixture, func(t *testing.T) {
			file, rendered, notes := convert(t, fixture)
			for name, got := range map[string]string{fixture + ".toml": rendered, fixture + ".notes": lines(notes)} {
				golden := filepath.Join("testdata", name)
				if *update {
					if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(golden)
				if err != nil {
					t.Fatal(err)
				}
				if got != string(want) {
					t.Errorf("%s:\n%s\nwant:\n%s", name, got, want)
				}
			}
			// What is rendered reads back as what was converted.
			parsed, _, err := config.Parse([]byte(rendered))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(parsed, file) {
				t.Errorf("parsed %+v\nwant %+v", parsed, file)
			}
		})
	}
}

func accounts(t *testing.T, rendered string) []config.Account {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(rendered), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestFourAccountsLoad(t *testing.T) {
	_, rendered, notes := convert(t, "four")
	got := accounts(t, rendered)
	if len(got) != 4 {
		t.Fatalf("%d accounts", len(got))
	}
	personal, zoho := got[0], got[3]
	if personal.Provider != config.Gmail || personal.Addr() != "imap.gmail.com:993" || personal.SMTP.Addr() != "smtp.gmail.com:465" ||
		personal.Username != "alex@example.com" || personal.DisplayName != "Alex Example" || personal.CheckInterval != 5*time.Minute {
		t.Errorf("personal = %+v", personal)
	}
	keychain := config.Keychain{Service: "aerc-gmail", Account: "alex@example.com"}
	if personal.Secret != keychain || personal.SMTP.Secret != nil {
		t.Errorf("secrets %+v, %+v", personal.Secret, personal.SMTP.Secret)
	}
	if want := []string{"INBOX", "[Gmail]/Starred", "[Gmail]/Important", "[Gmail]/Sent Mail", "[Gmail]/Drafts",
		"[Gmail]/All Mail", "[Gmail]/Spam", "[Gmail]/Trash"}; !slices.Equal(personal.Folders.Order, want) {
		t.Errorf("order = %q", personal.Folders.Order)
	}
	// All Mail keeps the role the server gives it.
	if want := map[string]mail.Role{"[Gmail]/Drafts": mail.RoleDrafts}; !reflect.DeepEqual(personal.Folders.Roles, want) {
		t.Errorf("roles = %v", personal.Folders.Roles)
	}
	if got[2].Provider != config.Gmail || got[2].Email != "alex@custom.example.com" {
		t.Errorf("custom domain = %+v", got[2])
	}
	want := map[string]mail.Role{"Archive": mail.RoleArchive, "Drafts": mail.RoleDrafts, "Sent": mail.RoleSent}
	if zoho.Provider != config.Generic || zoho.Addr() != "imappro.zoho.com:993" || !reflect.DeepEqual(zoho.Folders.Roles, want) ||
		zoho.Secret != (config.Keychain{Service: "aerc zoho", Account: "alex@zoho.example.com"}) {
		t.Errorf("zoho = %+v", zoho)
	}
	for _, n := range notes {
		if n.Key != "cache-headers" {
			t.Errorf("unexpected note: %s", n)
		}
	}
}

func TestNoSecretIsCopied(t *testing.T) {
	for _, fixture := range []string{"passwords", "unsupported", "outgoing"} {
		_, rendered, notes := convert(t, fixture)
		if got := rendered + lines(notes); strings.Contains(got, "s3cret") {
			t.Errorf("%s: a secret came through:\n%s", fixture, got)
		}
	}
}

func TestCredentialCommands(t *testing.T) {
	argv := func(words ...string) *config.Secret { return &config.Secret{Command: words} }
	shell := func(command string) *config.Secret { return argv("sh", "-c", command) }
	keychain := &config.Secret{Keychain: &config.Keychain{Service: "s v", Account: "a"}}
	for command, want := range map[string]*config.Secret{
		`security find-generic-password -s 's v' -a a -w`:          keychain,
		`/usr/bin/security find-generic-password -w -a a -s "s v"`: keychain,
		`security find-generic-password -s s\ v -a a -w`:           keychain,
		`security find-generic-password -l label -w`:               argv("security", "find-generic-password", "-l", "label", "-w"),
		`security find-generic-password -s s -w`:                   argv("security", "find-generic-password", "-s", "s", "-w"),
		`security find-generic-password -s s -a $USER -w`:          shell(`security find-generic-password -s s -a $USER -w`),
		`pass show mail/x`:                              argv("pass", "show", "mail/x"),
		`op read "op://Private/My Mail/pw"`:             argv("op", "read", "op://Private/My Mail/pw"),
		`get 'a|b' 'c$d' "e;f" g\|h "i\nj" ""`:          argv("get", "a|b", "c$d", "e;f", "g|h", `i\nj`, ""),
		`pass show x | head -1`:                         shell(`pass show x | head -1`),
		`gpg -qd ~/pw.gpg`:                              shell(`gpg -qd ~/pw.gpg`),
		`get "$HOME"`:                                   shell(`get "$HOME"`),
		`get $(whoami)`:                                 shell(`get $(whoami)`),
		"get `whoami`":                                  shell("get `whoami`"),
		`get x > /tmp/y`:                                shell(`get x > /tmp/y`),
		`cat /run/secrets/*`:                            shell(`cat /run/secrets/*`),
		`pass show work/echo`:                           argv("pass", "show", "work/echo"),
		`bash ~/bin/password.sh`:                        shell(`bash ~/bin/password.sh`),
		`security find-generic-password -s a=b -a a -w`: {Keychain: &config.Keychain{Service: "a=b", Account: "a"}},
		`get 'unterminated`:                             shell(`get 'unterminated`),
	} {
		file, _, err := aercimport.Import([]byte("[a]\nsource = imaps://a%40example.com@example.com\nsource-cred-cmd = "+command+"\n"), files)
		if err != nil {
			t.Fatal(err)
		}
		if got := file.Account[0].Password; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", command, got, want)
		}
	}
}

func TestACommandThatHoldsItsSecretIsNotCopied(t *testing.T) {
	for _, command := range []string{
		`sh -c 'echo s3cret'`,
		`true && echo s3cret`,
		`env echo s3cret`,
		`command echo s3cret`,
		`cat <<< s3cret`,
		`PW=s3cret printenv PW`,
		`(echo s3cret)`,
		`python3 -c 'print("s3cret")'`,
		// Other ways to say the same.
		`true&&echo s3cret`,
		`/bin/echo s3cret`,
		`e''cho s3cret`,
		`\printf s3cret`,
		`x=$(printf s3cret); printenv x`,
		`env PW=s3cret printenv PW`,
		`export PW=s3cret; printenv PW`,
		`/usr/bin/env bash -lc 'printenv PW s3cret'`,
		`cat <<END`,
		`perl -le 'print q(s3cret)'`,
		`ruby -I lib -e 'puts :s3cret'`,
		`node --eval 'console.log("s3cret")'`,
		`awk 'BEGIN{print "s3cret"}'`,
	} {
		ini := "[a]\nsource = imaps://a%40example.com@example.com\nsource-cred-cmd = " + command + "\n"
		file, notes, err := aercimport.Import([]byte(ini), files)
		if err != nil {
			t.Fatal(err)
		}
		written := string(aercimport.Render(file, notes))
		if strings.Contains(written, "s3cret") {
			t.Errorf("%s: the password is in the file:\n%s", command, written)
		}
		account := file.Account[0]
		if account.Password != nil || account.Enabled == nil || *account.Enabled || !strings.Contains(lines(notes), "was not copied") {
			t.Errorf("%s: %+v, notes:\n%s", command, account.Password, lines(notes))
		}
	}
}

func TestMissingFolderMapIsNoted(t *testing.T) {
	data, _ := files("four.conf")
	gone := func(string) ([]byte, error) { return nil, fs.ErrNotExist }
	file, notes, err := aercimport.Import(data, gone)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lines(notes), `account "Personal": folder-map: cannot read ~/.config/aerc/gmail-folders`) {
		t.Errorf("notes:\n%s", lines(notes))
	}
	if got := accounts(t, string(aercimport.Render(file, notes))); len(got) != 4 || got[0].Folders.Aliases != nil {
		t.Errorf("accounts = %+v", got)
	}
}

func TestMalformedINI(t *testing.T) {
	for content, want := range map[string]string{
		"[a]\nsource imaps//s3cret": "line 2",
		"[a\nsource = x":            "line 1",
		"[a]\n\n= s3cret":           "line 3",
		"source = imaps://s3cret@x": "no [account]",
		"":                          "no [account]",
	} {
		_, _, err := aercimport.Import([]byte(content), func(string) ([]byte, error) { return nil, errors.New("unused") })
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%q: err = %v, want %q", content, err, want)
		}
	}
}

func TestOutgoing(t *testing.T) {
	_, rendered, _ := convert(t, "outgoing")
	type sends struct {
		addr     string
		security config.Security
		password config.SecretSource // nil is the IMAP one
	}
	got := map[string]*sends{}
	for _, a := range accounts(t, rendered) {
		got[a.Name] = nil
		if a.SMTP != nil {
			got[a.Name] = &sends{a.SMTP.Addr(), a.SMTP.Security, a.SMTP.Secret}
		}
	}
	want := map[string]*sends{
		"TLS":      {"smtp.example.com:465", config.TLS, nil},
		"StartTLS": {"smtp.example.com:587", config.StartTLS, nil},
		"Login":    {"smtp.example.com:465", config.TLS, nil},
		"Upgraded": {"mail.example.com:25", config.StartTLS, nil},
		"Relay":    {"relay.example.net:465", config.TLS, config.Command{"pass", "show", "relay"}},
		"Stranger": nil, "Local": nil, "Anonymous": nil, "Sendmail": nil, "JMAP": nil,
	}
	if !reflect.DeepEqual(got, want) {
		for name := range want {
			t.Errorf("%s: %+v, want %+v", name, got[name], want[name])
		}
	}
	for _, a := range accounts(t, rendered) {
		if a.Name == "TLS" && a.From != (mail.Address{Name: "Kim Doe, PhD", Email: "kim@example.com"}) {
			t.Errorf("from = %+v", a.From)
		}
	}
}

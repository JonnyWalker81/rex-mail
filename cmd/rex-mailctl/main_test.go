package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rex-mail/internal/config"
	"rex-mail/internal/devimap"
	"rex-mail/internal/devsmtp"
)

func rexmailctl(args ...string) (stdout, stderr string, err error) {
	var out, errs bytes.Buffer
	err = run(args, &out, &errs)
	return out.String(), errs.String(), err
}

// home makes an XDG config directory with an aerc setup in it, and returns it.
func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", filepath.Dir(dir))
	if err := os.Mkdir(filepath.Join(dir, "aerc"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"accounts.conf": "[work]\nsource = imaps://me%40example.com@imap.example.com\n" +
			"source-cred-cmd = pass show mail\nfrom = me@example.com\nfolder-map = ~/" + filepath.Base(dir) + "/aerc/map\n",
		"map": "Sent = Sent Items\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, "aerc", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDryRunWritesNothing(t *testing.T) {
	dir := home(t)
	stdout, stderr, err := rexmailctl("import", "aerc", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	_, accounts, err := config.Parse([]byte(stdout))
	if err != nil || len(accounts) != 1 || accounts[0].Folders.Aliases["Sent Items"] != "Sent" {
		t.Errorf("stdout is not the config: %v\n%s", err, stdout)
	}
	for _, want := range []string{"work", "imap.example.com", "command", "1 aliased"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("summary does not mention %q:\n%s", want, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "rex-mail")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("wrote something: %v", err)
	}
}

func TestImportWritesAPrivateFileOnce(t *testing.T) {
	dir := home(t)
	path := filepath.Join(dir, "rex-mail", "config.toml")
	read := func() string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	private := func() {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, err %v", info.Mode(), err)
		}
		if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
			t.Errorf("left behind: %v", entries)
		}
	}
	if _, _, err := rexmailctl("import", "aerc"); err != nil {
		t.Fatal(err)
	}
	private()
	if out, _, err := rexmailctl("config", "validate"); err != nil || !strings.Contains(out, "1 enabled, 0 disabled") {
		t.Errorf("validate: %q, %v", out, err)
	}

	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rexmailctl("import", "aerc"); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("overwrite: %v", err)
	}
	if got := read(); got != "mine" {
		t.Errorf("file became %q", got)
	}

	if _, _, err := rexmailctl("import", "aerc", "--force"); err != nil {
		t.Fatal(err)
	}
	private()
	if !strings.Contains(read(), `name = "work"`) {
		t.Errorf("not replaced:\n%s", read())
	}
}

func TestConfigPathAndUsage(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x")
	if out, _, err := rexmailctl("config", "path"); err != nil || out != "/x/rex-mail/config.toml\n" {
		t.Errorf("path = %q, %v", out, err)
	}
	for _, args := range [][]string{{}, {"import"}, {"config"}, {"nonsense"}, {"config", "path", "extra"}} {
		if _, _, err := rexmailctl(args...); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}

func TestCheckListsFoldersAndMatches(t *testing.T) {
	server, err := devimap.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := server.WriteConfig(path); err != nil {
		t.Fatal(err)
	}
	out, _, err := rexmailctl("check", "--config", path, "--account", "dev", "--search", "from:ci")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Projects/rex"`, "Matches in INBOX: 1", "Build failed on main"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not hold %q:\n%s", want, out)
		}
	}
}

func TestValidateReportsAConfigThatOthersCanWrite(t *testing.T) {
	home(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if _, _, err := rexmailctl("import", "aerc", "--out", path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o620); err != nil {
		t.Fatal(err)
	}
	_, _, err := rexmailctl("config", "validate", "--config", path)
	if err == nil || !strings.Contains(err.Error(), "chmod go-w ") {
		t.Errorf("err = %v", err)
	}
}

func TestInitWritesTheSampleOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rex-mail", "config.toml")
	if _, _, err := rexmailctl("config", "init", "--out", path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, err %v", info.Mode(), err)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rexmailctl("config", "init", "--out", path); err == nil || !strings.Contains(err.Error(), "does not replace") {
		t.Errorf("err = %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "mine" {
		t.Errorf("file is now %q, err %v", data, err)
	}
}

// devConfig starts the dev servers and writes their config, and trusts the SMTP
// server's certificate.
func devConfig(t *testing.T, received func(devsmtp.Message) error) (*devimap.Server, *devsmtp.Server, string) {
	t.Helper()
	server, err := devimap.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	sink, err := devsmtp.New("127.0.0.1:0", devsmtp.Options{Received: received})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sink.Close() })
	server.SMTPPort = sink.Port()
	trust = sink.ClientTLS()
	t.Cleanup(func() { trust = nil })
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := server.WriteConfig(path); err != nil {
		t.Fatal(err)
	}
	return server, sink, path
}

func TestCheckSignsInToSMTPAndSendsNothing(t *testing.T) {
	_, sink, path := devConfig(t, nil)
	out, _, err := rexmailctl("check", "--config", path, "--account", "dev")
	if err != nil || !strings.Contains(out, "SMTP: signed in to 127.0.0.1:") {
		t.Errorf("%v\n%s", err, out)
	}
	if sink.Logins() != 1 || len(sink.Messages()) != 0 {
		t.Errorf("%d logins, %d messages", sink.Logins(), len(sink.Messages()))
	}
}

func TestErrorsCannotControlTheTerminal(t *testing.T) {
	if got := printable(errors.New("server said \x1b]0;pwned\x07\nline two")); got != "server said  ]0;pwned \nline two" {
		t.Errorf("printed %q", got)
	}
}

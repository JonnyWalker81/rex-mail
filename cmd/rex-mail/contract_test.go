package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"rex-mail/internal/devimap"
)

// asCommand makes the test binary behave as rex-mail itself.
const asCommand = "REXMAIL_TEST_AS_COMMAND"

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "rex" {
		rex()
		os.Exit(0)
	}
	if os.Getenv(asCommand) != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// process runs rex-mail as a program, with env added to an empty one.
func process(t *testing.T, env []string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append([]string{asCommand + "=1", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}, env...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return out.String(), errs.String(), cmd.ProcessState.ExitCode()
}

// lua/rexmail.lua calls these, and Rex starts the plugin with no arguments. The
// wording of a flag's error and of the help is not part of it.
func TestTheCommandLineContract(t *testing.T) {
	server, err := devimap.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	dir, err := filepath.EvalSymlinks(t.TempDir()) // an error names the file itself
	if err != nil {
		t.Fatal(err)
	}
	good, writable := filepath.Join(dir, "config.toml"), filepath.Join(dir, "writable.toml")
	for _, path := range []string{good, writable} {
		if err := server.WriteConfig(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(writable, 0o666); err != nil {
		t.Fatal(err)
	}
	const (
		plugin = "rex-mail is a block plugin that Rex starts itself."
		any    = "\x00" // something, whose wording is free
	)
	for _, tt := range []struct {
		args   string
		status int
		stdout string // what it starts with; "" is that nothing is printed
		stderr string // likewise
	}{
		{"", 1, "", plugin},
		{"nonsense", 1, "", plugin},
		{"nonsense --version", 1, "", plugin},
		{"help", 1, "", plugin},
		{"completion bash", 1, "", plugin},
		{"__complete --", 1, "", plugin},
		{"__completeNoDesc --", 1, "", plugin},
		{"--config " + good, 1, "", plugin},
		{"--json", 1, "", plugin},

		{"--version", 0, "rex-mail " + version + "\n", ""},
		{"--version nonsense", 0, "rex-mail " + version + "\n", ""},
		{"-h", 0, "", any},
		{"--help", 0, "", any},
		{"--help --nonsense", 0, "", any},
		{"--help=false --version", 0, "", any},
		{"--nonsense", 2, "", any},
		{"-version", 2, "", any},
		{"-help", 2, "", any},
		{"-hx --version", 2, "", any},
		{"-h=false --version", 0, "", any},
		{"--help=false -test.v", 0, "", any},
		{"-test.v", 2, "", any},
		{"-test.v --version", 2, "", any},
		{"--json -test.v --version", 2, "", any},
		{"--version completion", 0, "rex-mail " + version + "\n", ""},
		{"--version __complete --", 0, "rex-mail " + version + "\n", ""},
		{"--json __complete --", 1, "", plugin},
		{"--account -test.v --version", 0, "rex-mail " + version + "\n", ""},
		{"--limit many --list-unread", 2, "", any},
		{"--uid -1 --reply-info", 2, "", any},
		{"--conf x", 2, "", any},
		// One more than fits must not come round to the UID of another message.
		{"--uid 4294967297 --reply-info", 2, "", any},

		{"--list-accounts --json --config " + good, 0, `[{"name":"dev",`, ""},
		{"--config=" + good + " --json=true --list-accounts", 0, `[{"name":"dev",`, ""},
		{"--list-accounts --config " + good, 0, "dev\t", ""},
		{"--list-accounts --json --config " + writable, 1, "", "rex-mail: " + writable + " is writable by group or others."},
		{"--list-accounts", 1, "", "rex-mail: open " + filepath.Join(dir, "xdg", "rex-mail", "config.toml")},
		// The other account's password is wrong, which is said and does not fail.
		{"--list-unread --json --config " + good, 0, `[{"account":"dev",`, "rex-mail: account \"wrong-password\": "},
		{"--list-unread --limit 1 --config " + good, 0, "dev\t", "rex-mail: account \"wrong-password\": "},
		{"--list-unread --config " + writable, 1, "", "rex-mail: " + writable + " is writable by group or others."},
		{"--reply-info --json --account nobody --folder INBOX --uidvalidity 1 --uid 1 --config " + good, 1, "", "rex-mail: "},
		{"--reply-info --json --account dev --folder INBOX --uidvalidity 1 --uid 1 --config " + writable, 1, "", "rex-mail: " + writable + " is writable by group or others."},
	} {
		env := []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + filepath.Join(dir, "xdg"),
			"REX_MAIL_CONFIG=" + writable, "REXMAIL_CONFIG=" + writable, "CONFIG=" + writable}
		stdout, stderr, status := process(t, env, strings.Fields(tt.args)...)
		errOK := strings.HasPrefix(stderr, tt.stderr) && (stderr == "") == (tt.stderr == "")
		if tt.stderr == any {
			errOK = stderr != ""
		}
		if status != tt.status || !strings.HasPrefix(stdout, tt.stdout) || (stdout == "") != (tt.stdout == "") || !errOK {
			t.Errorf("rex-mail %s\nexits with %d, want %d\nprints %q\nand to stderr %q", tt.args, status, tt.status, stdout, stderr)
		}
	}
}

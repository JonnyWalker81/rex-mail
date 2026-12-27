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

// asCommand makes the test binary behave as rex-mailctl itself.
const asCommand = "REXMAIL_TEST_AS_COMMAND"

func TestMain(m *testing.M) {
	if os.Getenv(asCommand) != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// process runs rex-mailctl as a program, with env added to an empty one.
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

// The Lua module, the Nix configuration and people's scripts call these. The
// wording of a flag's error and of a command's help is not part of it.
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
	good, writable, draft := filepath.Join(dir, "config.toml"), filepath.Join(dir, "writable.toml"), filepath.Join(dir, "draft.txt")
	for _, path := range []string{good, writable} {
		if err := server.WriteConfig(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(writable, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(draft, []byte("From: dev@example.com\nTo: ada@example.org\nSubject: x\n\nx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const usageError = "rex-mailctl: usage:\n  rex-mailctl check [--config PATH]"
	home := []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + filepath.Join(dir, "xdg")}

	for _, tt := range []struct {
		args   string
		status int
		stdout string // what it starts with; "" is that nothing is printed
		stderr string // likewise
	}{
		{"", 1, "", usageError},
		{"-h", 1, "", usageError},
		{"--help", 1, "", usageError},
		{"help", 1, "", usageError},
		{"help check", 1, "", usageError},
		{"nonsense", 1, "", usageError},
		{"chek", 1, "", usageError},
		{"import", 1, "", usageError},
		{"import --help", 1, "", usageError},
		{"import mutt", 1, "", usageError},
		{"config", 1, "", usageError},
		{"config nonsense", 1, "", usageError},
		{"--config " + good + " check", 1, "", usageError},
		{"completion bash", 1, "", usageError},
		{"__complete check --", 1, "", usageError},
		{"__completeNoDesc check --", 1, "", usageError},

		// Nothing comes between the words of a command.
		{"--help config path", 1, "", usageError},
		{"-h=false config path", 1, "", usageError},
		{"-- config path", 1, "", usageError},
		{"-- nonsense config path", 1, "", usageError},
		{"-test.v config path", 1, "", usageError},
		{"-h __complete check --", 1, "", usageError},
		{"config -h path", 1, "", usageError},
		{"config -h init --out " + filepath.Join(dir, "never.toml"), 1, "", usageError},
		{"config -- nonsense path", 1, "", usageError},
		{"import --help aerc --from " + draft + " --out " + good + " --force", 1, "", usageError},
		{"--help send --account dev --draft " + draft + " --config " + good + " --yes", 1, "", usageError},

		{"config path", 0, filepath.Join(dir, "xdg", "rex-mail", "config.toml") + "\n", ""},
		{"config path extra -h", 1, "", "rex-mailctl: unexpected argument \"extra\"\n"},
		{"config path -- -h", 1, "", "rex-mailctl: unexpected argument \"-h\"\n"},
		{"config path __complete", 1, "", "rex-mailctl: unexpected argument \"__complete\"\n"},
		{"config path extra", 1, "", "rex-mailctl: unexpected argument \"extra\"\n"},
		{"config validate --config " + good, 0, good + " is valid: 2 enabled, 0 disabled\n", ""},
		{"config validate --config=" + good, 0, good + " is valid: 2 enabled, 0 disabled\n", ""},
		{"config validate --config /nowhere --config " + good, 0, good + " is valid", ""},
		{"config validate --config " + writable, 1, "", "rex-mailctl: " + writable + " is writable by group or others."},
		{"config validate", 1, "", "rex-mailctl: open " + filepath.Join(dir, "xdg", "rex-mail", "config.toml")},
		{"config validate extra --config " + good, 1, "", "rex-mailctl: unexpected argument \"extra\"\n"},
		{"config init --out " + good, 1, "", "rex-mailctl: " + good + " exists, and config init does not replace it\n"},
		{"config init --out " + filepath.Join(dir, "new.toml"), 0, "Wrote " + filepath.Join(dir, "new.toml") + "\n", ""},

		{"check --config " + good + " --account dev", 0, "dev: ", ""},
		{"check --config " + good + " --account dev --watch=false --search from:ci", 0, "dev: ", ""},
		{"check --config " + good + " --account nobody", 1, "", "rex-mailctl: " + good + " has no enabled account \"nobody\"\n"},
		{"check --config " + good + " --watch", 1, "", "rex-mailctl: --watch follows one account; name it with --account\n"},
		{"check --config " + writable, 1, "", "rex-mailctl: " + writable + " is writable by group or others."},
		{"check --search is:nonsense", 1, "", "rex-mailctl: --search: "},

		{"import aerc --from /nowhere/accounts.conf --dry-run", 1, "", "rex-mailctl: open /nowhere/accounts.conf"},
		{"import aerc --out " + good, 1, "", "rex-mailctl: " + good + " exists; --force replaces it"},

		{"send", 1, "", "rex-mailctl: send wants --account and --draft\n"},
		{"send --account dev --draft " + draft + " --config " + writable + " --yes", 1, "", "rex-mailctl: " + writable + " is writable by group or others."},
		{"send --account nobody --draft " + draft + " --config " + good + " --yes", 1, "", "rex-mailctl: " + good + " has no enabled account"},
		{"send --account dev --draft " + draft + " --config " + good + " --yes", 1, "", "rex-mailctl: account \"dev\": "},
	} {
		// Nothing in the environment changes what is read or how strictly.
		env := append(home, "REX_MAILCTL_CONFIG="+writable, "REXMAILCTL_CONFIG="+writable, "CONFIG="+writable)
		stdout, stderr, status := process(t, env, strings.Fields(tt.args)...)
		if status != tt.status || !starts(stdout, tt.stdout) || !starts(stderr, tt.stderr) {
			t.Errorf("rex-mailctl %s\nexits with %d, want %d\nprints %q\nand to stderr %q", tt.args, status, tt.status, stdout, stderr)
		}
	}
}

func starts(got, want string) bool {
	if want == "" {
		return got == ""
	}
	return strings.HasPrefix(got, want)
}

func TestFlagsThatAreWrongAndHelp(t *testing.T) {
	commands := map[string][]string{
		"check": {"--config", "--account", "--search", "--watch"}, "send": {"--config", "--account", "--draft", "--dry-run", "--yes"},
		"import aerc": {"--from", "--out", "--dry-run", "--force"}, "config init": {"--out"}, "config validate": {"--config"}, "config path": nil,
	}
	for name, flags := range commands {
		for _, wrong := range []string{"--nonsense", "--conf=x", "--watch=perhaps", "-config", "-test.v", "-yes", "-help", "-hx"} {
			stdout, stderr, status := process(t, nil, append(strings.Fields(name), wrong)...)
			if status != 1 || stdout != "" || !strings.Contains("\n"+stderr, "\nrex-mailctl: ") {
				t.Errorf("%s %s: exits with %d, prints %q and %q", name, wrong, status, stdout, stderr)
			}
		}
		for _, help := range []string{"-h", "--help"} {
			stdout, stderr, status := process(t, nil, append(strings.Fields(name), help)...)
			if status != 0 || stdout != "" {
				t.Errorf("%s %s: exits with %d and prints %q", name, help, status, stdout)
			}
			for _, flag := range flags {
				if !strings.Contains(stderr, flag[1:]) {
					t.Errorf("%s %s does not name %s:\n%s", name, help, flag, stderr)
				}
			}
		}
	}
}

// internal/config reads the config file, and nothing else may: Viper would take
// settings from the environment and pass over keys that it does not know.
func TestNothingElseReadsTheConfig(t *testing.T) {
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mod), "spf13/viper") {
		t.Error("go.mod has Viper")
	}
}

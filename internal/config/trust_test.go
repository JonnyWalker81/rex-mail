//go:build !windows

package config_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rex-mail/internal/config"
)

// put writes a good config file with the given modes of the file and its
// directory, whatever the umask.
func put(t *testing.T, dirMode, fileMode fs.FileMode) (path string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "it's here")
	path = filepath.Join(dir, "config.toml")
	if err := errors.Join(os.Mkdir(dir, 0o700), os.WriteFile(path, []byte(minimal), 0o600),
		os.Chmod(path, fileMode), os.Chmod(dir, dirMode)); err != nil {
		t.Fatal(err)
	}
	return path
}

// refused checks that Load blames at, and offers to fix it with command.
func refused(t *testing.T, path, at, command string) {
	t.Helper()
	accounts, err := config.Load(path)
	var unsafe *config.UnsafeError
	if !errors.As(err, &unsafe) {
		t.Fatalf("accounts %+v, err %v", accounts, err)
	}
	// The temporary directory may itself be behind a symlink.
	real, err2 := filepath.EvalSymlinks(at)
	if err2 != nil {
		t.Fatal(err2)
	}
	if unsafe.Path != real && unsafe.Path != at {
		t.Errorf("blames %q, want %q", unsafe.Path, at)
	}
	if !strings.HasPrefix(unsafe.Fix, command) || !strings.Contains(err.Error(), unsafe.Fix) || !strings.Contains(err.Error(), unsafe.Path) {
		t.Errorf("fix %q in error %q", unsafe.Fix, err)
	}
}

func TestLoadRefusesWhatOthersCanWrite(t *testing.T) {
	for name, tt := range map[string]struct {
		dir, file fs.FileMode
		atDir     bool
	}{
		"group writes the file":       {0o700, 0o620, false},
		"others write the file":       {0o700, 0o602, false},
		"group writes the directory":  {0o770, 0o600, true},
		"others write the directory":  {0o707, 0o600, true},
		"sticky does not save a file": {0o700, 0o666, false},
	} {
		t.Run(name, func(t *testing.T) {
			path := put(t, tt.dir, tt.file)
			at := path
			if tt.atDir {
				at = filepath.Dir(path)
			}
			refused(t, path, at, "chmod go-w '")
		})
	}
}

func TestLoadAcceptsWhatOthersCanOnlyRead(t *testing.T) {
	for name, tt := range map[string]struct{ dir, file fs.FileMode }{
		"private":            {0o700, 0o600},
		"readable by all":    {0o755, 0o644},
		"read only":          {0o555, 0o444},
		"a sticky directory": {0o777 | fs.ModeSticky, 0o444},
	} {
		t.Run(name, func(t *testing.T) {
			path := put(t, tt.dir, tt.file)
			t.Cleanup(func() { os.Chmod(filepath.Dir(path), 0o700) })
			if _, err := config.Load(path); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestLoadChecksWhereASymlinkLeads(t *testing.T) {
	link := func(t *testing.T, target string) string {
		t.Helper()
		path := filepath.Join(filepath.Dir(put(t, 0o700, 0o600)), "link.toml")
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return path
	}

	good := put(t, 0o755, 0o444)
	if _, err := config.Load(link(t, good)); err != nil {
		t.Error(err)
	}
	bad := put(t, 0o700, 0o660)
	refused(t, link(t, bad), bad, "chmod go-w ")
	open := put(t, 0o777, 0o600)
	refused(t, link(t, open), filepath.Dir(open), "chmod go-w ")

	// Whoever can write where the link is can point it elsewhere.
	path := link(t, good)
	if err := os.Chmod(filepath.Dir(path), 0o770); err != nil {
		t.Fatal(err)
	}
	refused(t, path, filepath.Dir(path), "chmod go-w ")

	if _, err := config.Load(link(t, good+".gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("dangling link: %v", err)
	}
}

func TestLoadRefusesAnotherUsersFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root's files are allowed")
	}
	path := put(t, 0o700, 0o600)
	config.PretendToBe(t, os.Getuid()+1)
	refused(t, path, path, "sudo chown ")
}

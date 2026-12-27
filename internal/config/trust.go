package config

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// UnsafeError says that someone other than the user could change what a config
// file says, and so which commands rex-mail runs.
type UnsafeError struct {
	Path    string // the file or directory at fault
	Problem string
	Fix     string // a command that fixes it
}

func (e *UnsafeError) Error() string {
	return fmt.Sprintf("%s %s. The config file names commands that rex-mail runs. Fix it with: %s", e.Path, e.Problem, e.Fix)
}

// Read returns the content of the config file at path. It returns an
// *UnsafeError if the file, its directory, or the directory of a symlink that
// leads to it belongs to another user, root aside, or is writable by group or
// others. Readable by others is fine: the file holds no secrets.
func Read(path string) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		// Name the file asked for, not the step of the way that is missing.
		if step, ok := err.(*fs.PathError); ok {
			err = step.Err
		}
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	// The checks and the read are of one open file, not of a name that could
	// come to mean another in between.
	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := trusted(resolved, info); err != nil {
		return nil, err
	}
	for _, dir := range []string{filepath.Dir(resolved), filepath.Dir(path)} {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, err
		}
		if err := trusted(dir, info); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(f)
}

// quote makes path one word of a shell command.
func quote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

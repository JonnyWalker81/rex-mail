//go:build !windows

package config

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// userID is the user that files have to belong to.
var userID = os.Getuid

func trusted(path string, info fs.FileInfo) error {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != 0 && int(stat.Uid) != userID() {
		return &UnsafeError{path, fmt.Sprintf("belongs to another user (uid %d)", stat.Uid),
			fmt.Sprintf("sudo chown %d %s && chmod go-w %[2]s", userID(), quote(path))}
	}
	// In a sticky directory, such as /nix/store, nobody can replace a file that
	// is not theirs.
	sticky := info.IsDir() && info.Mode()&fs.ModeSticky != 0
	if info.Mode().Perm()&0o022 != 0 && !sticky {
		return &UnsafeError{path, "is writable by group or others", "chmod go-w " + quote(path)}
	}
	return nil
}

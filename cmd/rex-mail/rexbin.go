package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// rexBinary is the rex executable. Rex starts plugins with a bare PATH, so rex
// is often not on it.
func rexBinary() (string, error) {
	home, _ := os.UserHomeDir()
	return findRex(os.Getenv("REXMAIL_REX"), exec.LookPath, parentExecutable, home, executable)
}

// findRex takes the first of: the path the user named, rex on PATH, the server
// that started this plugin, and the places rex is installed to.
func findRex(named string, lookPath func(string) (string, error), parent func() string, home string, usable func(string) bool) (string, error) {
	if named != "" {
		if filepath.IsAbs(named) && usable(named) {
			return named, nil
		}
		return "", errors.New("REXMAIL_REX is not the absolute path of a program: " + named)
	}
	if path, err := lookPath("rex"); err == nil {
		return path, nil
	}
	places := []string{"/usr/local/bin/rex", "/opt/homebrew/bin/rex", "/usr/bin/rex"}
	if home != "" {
		places = append([]string{filepath.Join(home, ".local", "bin", "rex")}, places...)
	}
	if server := parent(); filepath.Base(server) == "rex" {
		places = append([]string{server}, places...)
	}
	for _, path := range places {
		if filepath.IsAbs(path) && usable(path) {
			return path, nil
		}
	}
	return "", errors.New("the rex command was not found: put it on the PATH that Rex starts plugins with, or set REXMAIL_REX to its absolute path in the plugin's env")
}

// parentExecutable is the program that started this one, which for a plugin is
// the Rex server, or "" if it cannot be told.
func parentExecutable() string {
	parent := strconv.Itoa(os.Getppid())
	if path, err := os.Readlink("/proc/" + parent + "/exe"); err == nil {
		return path
	}
	out, err := exec.Command("/bin/ps", "-o", "comm=", "-p", parent).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

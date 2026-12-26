//go:build !windows

// Package testumask is imported for its effect by tests that write a config
// file in a temporary directory. rex-mail refuses one that the group can write,
// which the directories are under a umask of 002.
package testumask

import "syscall"

func init() { syscall.Umask(0o022) }

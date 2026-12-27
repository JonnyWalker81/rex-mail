package config

import "io/fs"

// Windows permissions are not checked.
func trusted(string, fs.FileInfo) error { return nil }

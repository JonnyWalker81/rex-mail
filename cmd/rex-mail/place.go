package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"rex-mail/internal/ui"
)

// placeFile keeps where a block is: names and numbers of folders and messages,
// and the search typed, but nothing of a message and nothing that signs in. ""
// keeps nothing.
//
// The server can ask a plugin to save a block, but in Rex 1.1.0-preview.2 it
// does so too seldom to restore from, so the file is written on each change.
type placeFile string

func placeFileOf(stateDir, block string) placeFile {
	if stateDir == "" {
		return ""
	}
	name := strings.NewReplacer(":", "-", "/", "-", `\`, "-").Replace(block)
	return placeFile(filepath.Join(stateDir, "blocks", name+".json"))
}

func (f placeFile) load() (ui.Place, bool) {
	var place ui.Place
	if f == "" {
		return place, false
	}
	data, err := os.ReadFile(string(f))
	if err != nil || json.Unmarshal(data, &place) != nil {
		return ui.Place{}, false
	}
	return place, true
}

// save replaces the file, which only its owner can read.
func (f placeFile) save(place ui.Place) error {
	if f == "" {
		return nil
	}
	data, err := json.Marshal(place)
	if err != nil {
		return err
	}
	dir := filepath.Dir(string(f))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, "place-*") // mode 600
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if err := errors.Join(err, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), string(f))
}

func (f placeFile) remove() error {
	if f == "" {
		return nil
	}
	if err := os.Remove(string(f)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

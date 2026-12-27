package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"rex-mail/internal/mail"
)

// draftState is how far a message that is being written has come.
type draftState string

const (
	stateEditing draftState = "editing" // an editor has it
	stateReview  draftState = "review"  // it waits for the user
	stateQueued  draftState = "queued"  // to be sent, at NotBefore or later
	stateSending draftState = "sending" // the server may have it
	stateSent    draftState = "sent"    // the server took it; copy and flag are left
	stateSaving  draftState = "saving"  // to the drafts folder
)

// draftRecord is one message being written, as it is kept on disk. Its text is
// in a file of its own beside the record, which the editor writes.
type draftRecord struct {
	NotBefore time.Time `json:"not_before,omitzero"`
	Attempts  int       `json:"attempts,omitempty"` // that did not reach the server
	// Built is the message that the user confirmed, from then until it is sent
	// or taken back. Every attempt sends it, whatever becomes of the text.
	Built *builtMessage `json:"built,omitempty"`
	Filed bool          `json:"filed,omitempty"` // the sent copy is saved
	// Stuck says that nothing more will be done without the user.
	Stuck bool `json:"stuck,omitempty"`

	ID string `json:"id"`
	// Config, Account and Identity name the account that the draft was started
	// from. It is sent from no other.
	Config   string     `json:"config"`
	Account  string     `json:"account"`
	Identity string     `json:"identity"`
	State    draftState `json:"state"`
	Block    string     `json:"block"` // the one that asked for it
	Created  time.Time  `json:"created"`
	// Template is the text as the editor was first given it, "" once the
	// draft has been changed.
	Template string `json:"template,omitempty"`
	// Answers is the message that gets the answered flag once this is sent.
	Answers *mail.MessageID `json:"answers,omitempty"`
	// Replaces is the copy in the drafts folder that this was opened from.
	Replaces *mail.MessageID `json:"replaces,omitempty"`
	// Sizes is the sizes of the parts of the original that can go along.
	Sizes map[int]int `json:"sizes,omitempty"`
	// Warning is what to look at before sending, found when it was made.
	Warning string `json:"warning,omitempty"`
	Problem string `json:"problem,omitempty"` // why it has not gone

	// known is the Rev that rex-mail itself left on disk, or that the user asked
	// to read again.
	known string
	// changed says that the blocks have been told of another.
	changed bool
}

// draftStore is the directory of the drafts, one directory each, which only its
// owner can read.
type draftStore string

const (
	recordName  = "record.json"
	textName    = "draft.txt"
	messageName = "message.eml"
	pipeName    = "editor.pipe"
	goneSuffix  = ".gone"
)

func (s draftStore) path(id, name string) string { return filepath.Join(string(s), id, name) }

// create keeps a new draft, its text before its record, so that a record always
// has a text.
func (s draftStore) create(r *draftRecord, text string) error {
	r.ID = strings.ToLower(rand.Text())
	if err := os.MkdirAll(filepath.Join(string(s), r.ID), 0o700); err != nil {
		return err
	}
	if err := s.writeText(r.ID, text); err != nil {
		return err
	}
	return s.save(r)
}

func (s draftStore) save(r *draftRecord) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeDurably(s.path(r.ID, recordName), data)
}

func (s draftStore) writeText(id, text string) error {
	return writeDurably(s.path(id, textName), []byte(text))
}

// writeMessage keeps the bytes to send of a draft, and returns their digest.
func (s draftStore) writeMessage(id string, raw []byte) (digest string, err error) {
	return digestOf(raw), writeDurably(s.path(id, messageName), raw)
}

// message is the bytes that writeMessage kept, if they are still those.
func (s draftStore) message(id, digest string) ([]byte, error) {
	raw, err := os.ReadFile(s.path(id, messageName))
	if err == nil && digestOf(raw) != digest {
		err = errors.New("the message is not the one that was confirmed")
	}
	return raw, err
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s draftStore) text(id string) (string, error) {
	data, err := os.ReadFile(s.path(id, textName))
	return string(data), err
}

// remove takes a draft away. The rename is what removes it: a crash afterwards
// leaves only files that load clears away.
func (s draftStore) remove(id string) error {
	dir := filepath.Join(string(s), id)
	if err := os.Rename(dir, dir+goneSuffix); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	syncDir(string(s))
	return os.RemoveAll(dir + goneSuffix)
}

// load is the drafts that are kept, oldest first.
func (s draftStore) load() ([]*draftRecord, error) {
	entries, err := os.ReadDir(string(s))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*draftRecord
	var failed []error
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), goneSuffix) {
			failed = append(failed, os.RemoveAll(filepath.Join(string(s), entry.Name())))
			continue
		}
		data, err := os.ReadFile(s.path(entry.Name(), recordName))
		if errors.Is(err, fs.ErrNotExist) {
			continue // a crash before its record was written
		}
		var r draftRecord
		if err == nil {
			err = json.Unmarshal(data, &r)
		}
		if err != nil || r.ID != entry.Name() {
			failed = append(failed, errors.Join(errors.New("unreadable draft "+entry.Name()), err))
			continue
		}
		out = append(out, &r)
	}
	slices.SortStableFunc(out, func(a, b *draftRecord) int { return a.Created.Compare(b.Created) })
	return out, errors.Join(failed...)
}

// writeDurably replaces the file at path, and returns once the new content
// would survive a crash of the machine. Only its owner can read it.
func writeDurably(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "new-*") // mode 600
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if err := errors.Join(err, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"rex-mail/internal/compose"
)

// attach adds the file at path to a draft under review.
func (o *outbox) attach(id, path string) error {
	path, err := expandHome(strings.TrimSpace(path))
	if err != nil {
		return err
	}
	file, err := attachable(path)
	if err != nil {
		return err
	}
	return o.rewrite(id, func(r *draftRecord, d *compose.Draft) error {
		d.Attachments = append(d.Attachments, compose.Attachment{Path: path})
		if limit := o.settings(r).MaxAttachments; max(file.Size(), o.attachedSize(*d, *r)) > limit {
			return fmt.Errorf("the attachments would be larger than the %d MB allowed, with %s", limit>>20, filepath.Base(path))
		}
		return nil
	})
}

// detach takes the attachment at index off a draft under review.
func (o *outbox) detach(id string, index int) error {
	return o.rewrite(id, func(_ *draftRecord, d *compose.Draft) error {
		if index < 0 || index >= len(d.Attachments) {
			return errors.New("there is no such attachment")
		}
		d.Attachments = slices.Delete(d.Attachments, index, index+1)
		return nil
	})
}

// rewrite changes the text of a draft under review.
func (o *outbox) rewrite(id string, change func(*draftRecord, *compose.Draft) error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateReview {
		return errors.New("that draft cannot be changed now")
	}
	if err := o.writable(); err != nil {
		return err
	}
	now := o.read(r)
	switch {
	case now.Rev != r.known:
		return errChanged
	case now.err != nil:
		return fmt.Errorf("put the draft right first: %w", now.err)
	}
	if err := change(r, &now.draft); err != nil {
		return err
	}
	if err := o.store.writeText(id, now.draft.Text()); err != nil {
		return err
	}
	r.known = o.read(r).Rev
	o.publish()
	return nil
}

// expandHome reads a ~ at the start of a path.
func expandHome(path string) (string, error) {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || rest != "" && !strings.HasPrefix(rest, "/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, rest), nil
}

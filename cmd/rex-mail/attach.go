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
	size, err := attachable(path)
	if err != nil {
		return err
	}
	return o.rewrite(id, func(r *draftRecord, d *compose.Draft) error {
		d.Attachments = append(d.Attachments, compose.Attachment{Path: path})
		if limit := o.settings(r).MaxAttachments; max(size, o.attachedSize(*d, *r)) > limit {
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
	text, err := o.store.text(id)
	if err != nil {
		return err
	}
	draft, err := compose.ParseText(text)
	if err != nil {
		return fmt.Errorf("put the draft right first: %w", err)
	}
	if err := change(r, &draft); err != nil {
		return err
	}
	if err := o.store.writeText(id, draft.Text()); err != nil {
		return err
	}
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

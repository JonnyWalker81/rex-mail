package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"rex-mail/internal/compose"
	"rex-mail/internal/mail"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// previewLines is how much of a draft's body the review pane is given.
const previewLines = 40

// content is what a message says, as the review pane shows it.
type content struct {
	// Rev stands for the text of the draft and the state of the files that it
	// attaches: another Rev is another message.
	Rev         string
	Envelope    compose.Envelope
	Subject     string
	Attachments []ui.Attached
	Preview     []string
	More        int // lines of the body after Preview
}

// builtMessage is a message as it was when the user confirmed it. The bytes are
// in a file beside the record.
type builtMessage struct {
	Content content
	Digest  string // of the bytes
}

// reading is a draft as its text and its files are now.
type reading struct {
	content
	draft   compose.Draft
	err     error // the text cannot be read, so there is no more than Rev
	invalid error // why it cannot be sent, err or another
}

// parseDraft reads the text of a draft, and a ~ at the start of a file to attach
// as the home directory.
func parseDraft(text string) (compose.Draft, error) {
	draft, err := compose.ParseText(text)
	if err != nil {
		return draft, err
	}
	for i, a := range draft.Attachments {
		if draft.Attachments[i].Path, err = expandHome(a.Path); err != nil {
			return draft, err
		}
	}
	return draft, nil
}

func (o *outbox) read(r *draftRecord) reading {
	text, err := o.store.text(r.ID)
	if err != nil {
		return reading{err: err, invalid: err}
	}
	rev := sha256.New()
	io.WriteString(rev, text)
	sum := func() string { return hex.EncodeToString(rev.Sum(nil)) }
	draft, err := parseDraft(text)
	if err != nil {
		return reading{content: content{Rev: sum()}, err: err, invalid: err}
	}
	out := reading{draft: draft, invalid: draft.Validate()}
	out.Envelope, out.Subject = draft.Envelope(), draft.Subject
	total := int64(0)
	for _, a := range draft.Attachments {
		attached := ui.Attached{Name: term.Clean(a.Name, ' '), Size: -1}
		if a.Path == "" {
			if size, ok := r.Sizes[a.Part]; ok {
				attached.Size = int64(size)
			}
		} else {
			attached.Name = term.Clean(cmp.Or(a.Name, filepath.Base(a.Path)), ' ')
			file, err := attachable(a.Path)
			if err != nil {
				out.invalid = fmt.Errorf("attachment: %w", err)
				fmt.Fprintf(rev, "\x00%v", err)
			} else {
				attached.Size = file.Size()
				fmt.Fprintf(rev, "\x00%d %s", file.Size(), file.ModTime().Format(time.RFC3339Nano))
			}
		}
		total += max(attached.Size, 0)
		out.Attachments = append(out.Attachments, attached)
	}
	if limit := o.settings(r).MaxAttachments; total > limit {
		out.invalid = fmt.Errorf("the attachments are larger than the %d MB allowed", limit>>20)
	}
	lines := strings.Split(strings.TrimRight(draft.Body, "\n"), "\n")
	out.More = max(len(lines)-previewLines, 0)
	for _, line := range lines[:len(lines)-out.More] {
		out.Preview = append(out.Preview, term.Clean(line, ' '))
	}
	out.Rev = sum()
	return out
}

// item is a draft as the screen shows it: the message that was built of it, once
// there is one, and else what is on disk.
func (o *outbox) item(r *draftRecord) ui.Outgoing {
	out := ui.Outgoing{ID: r.ID, State: ui.OutgoingState(r.State), Account: term.Clean(r.Account, ' '),
		Warning: r.Warning, Problem: term.Clean(r.Problem, ' '), Stuck: r.Stuck}
	if o.counting(r) {
		out.Wait = int(time.Until(r.NotBefore)/time.Second) + 1
	}
	if o.refused != nil {
		out.ReadOnly = term.Clean(o.refused.Error(), ' ')
	}
	var shown content
	if r.Built != nil {
		shown = r.Built.Content
	} else {
		now := o.read(r)
		shown = now.content
		out.Changed = r.State == stateReview && now.Rev != r.known && o.refused == nil
		if now.invalid != nil {
			out.Invalid = term.Clean(now.invalid.Error(), ' ')
		}
	}
	clean := func(list ...mail.Address) (out []mail.Address) {
		for _, a := range list {
			out = append(out, mail.Address{Name: term.Clean(a.Name, ' '), Email: a.Email}) // Email is plain ASCII
		}
		return out
	}
	out.Rev, out.From = shown.Rev, clean(shown.Envelope.From)[0]
	out.To, out.Cc, out.Bcc = clean(shown.Envelope.To...), clean(shown.Envelope.Cc...), clean(shown.Envelope.Bcc...)
	out.Subject = term.Clean(shown.Subject, ' ')
	out.Attachments, out.Preview, out.More = shown.Attachments, shown.Preview, shown.More
	return out
}

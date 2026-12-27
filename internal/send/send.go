// Package send takes a draft the rest of the way: it reads what the draft
// attaches, builds the message, sends it and files the copy.
package send

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"time"

	"rex-mail/internal/compose"
	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/smtp"
	"rex-mail/internal/render"
)

// Mailbox is the account's mail, as far as sending needs it.
type Mailbox interface {
	mail.Backend
	// FilesSentMail reports whether the server keeps sent mail by itself.
	FilesSentMail(context.Context) (bool, error)
}

// Message is a draft made ready to send.
type Message struct {
	From       string   // the envelope sender
	Recipients []string // the envelope recipients, those in Bcc too
	Raw        []byte   // what is sent and filed, which names no Bcc
}

// Prepare checks the draft and builds its message. It reads the files the draft
// attaches, limit bytes at most, and fetches the original only if a part of it
// goes along. account is the name of the one that mailbox reads.
func Prepare(ctx context.Context, mailbox mail.Backend, account string, d compose.Draft, limit int64, now time.Time) (Message, error) {
	if err := d.Validate(); err != nil {
		return Message{}, err
	}
	files, err := Files(ctx, mailbox, account, d, limit)
	if err != nil {
		return Message{}, err
	}
	raw, err := compose.Build(d, compose.NewStamp(d.From, now), files)
	if err != nil {
		return Message{}, err
	}
	return Message{From: d.From.Email, Recipients: d.Recipients(), Raw: raw}, nil
}

// Files is the content of what the draft attaches. More than limit bytes of it
// is refused, before anything is read if the files on disk alone are more.
func Files(ctx context.Context, mailbox mail.Backend, account string, d compose.Draft, limit int64) ([]compose.File, error) {
	tooLarge := fmt.Errorf("the attachments are larger than the %d MB allowed", limit>>20)
	onDisk := int64(0)
	for _, a := range d.Attachments {
		if a.Path == "" {
			continue
		}
		size, err := fileSize(a.Path)
		if err != nil {
			return nil, fmt.Errorf("attachment: %w", err)
		}
		if onDisk += size; onDisk > limit {
			return nil, tooLarge
		}
	}
	var original *render.Mail
	var files []compose.File
	left := limit
	add := func(f compose.File) error {
		if left -= int64(len(f.Data)); left < 0 {
			return tooLarge
		}
		files = append(files, f)
		return nil
	}
	for _, a := range d.Attachments {
		if a.Path != "" {
			file, err := readFile(a, left)
			if err != nil {
				return nil, fmt.Errorf("attachment: %w", err)
			}
			if err := add(file); err != nil {
				return nil, err
			}
			continue
		}
		if original == nil {
			parsed, err := fetchOriginal(ctx, mailbox, account, d)
			if err != nil {
				return nil, fmt.Errorf("the original message: %w", err)
			}
			original = &parsed
		}
		i := a.Part - 1
		if i >= len(original.Attachments) {
			return nil, fmt.Errorf("the original message has no attachment %d", a.Part)
		}
		part := original.Attachments[i]
		if a.Name != "" {
			part.Name = a.Name
		}
		if err := add(compose.File{Name: part.Name, Type: part.Type, Data: original.AttachmentData(i)}); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// fetchOriginal is the message that d takes parts from, once it has been made
// sure that it is that one.
func fetchOriginal(ctx context.Context, mailbox mail.Backend, account string, d compose.Draft) (render.Mail, error) {
	if d.OriginalAccount != account {
		return render.Mail{}, fmt.Errorf("it is of another account: the draft names %q, and this is %q", d.OriginalAccount, account)
	}
	fetched, err := mailbox.Fetch(ctx, *d.Original)
	if err != nil {
		return render.Mail{}, err
	}
	if want := cmp.Or(d.OriginalMessageID, d.InReplyTo); want != "" {
		found, err := compose.ParseOriginal(ctx, *d.Original, fetched.Raw)
		if err != nil {
			return render.Mail{}, err
		}
		if found.MessageID != want {
			return render.Mail{}, errors.New("it is not the one the draft was made from")
		}
	}
	return render.Parse(fetched.Raw)
}

func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	// A device or a pipe could be read for ever.
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%s is not a file", path)
	}
	return info.Size(), nil
}

// readFile reads a file that may have grown since its size was asked for, up to
// one byte past limit.
func readFile(a compose.Attachment, limit int64) (compose.File, error) {
	f, err := os.Open(a.Path)
	if err != nil {
		return compose.File{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return compose.File{}, err
	}
	name := a.Name
	if name == "" {
		name = filepath.Base(a.Path)
	}
	return compose.File{Name: name, Type: mime.TypeByExtension(filepath.Ext(name)), Data: data}, nil
}

// NotFiledError means the message was sent and no copy of it was saved. Do not
// send it again.
type NotFiledError struct{ Err error }

func (e *NotFiledError) Error() string {
	return "the message was sent, but no copy was saved: " + e.Err.Error()
}
func (e *NotFiledError) Unwrap() error { return e.Err }

// Deliver sends m through the account's SMTP server and saves a copy in the
// sent folder, which it returns. The folder is "" where the server saves its own
// copy. A nil tlsConfig trusts the system's roots.
func Deliver(ctx context.Context, account config.Account, mailbox Mailbox, tlsConfig *tls.Config, m Message) (folder string, err error) {
	if err := smtp.Send(ctx, account, tlsConfig, m.From, m.Recipients, m.Raw); err != nil {
		return "", err
	}
	folder, err = File(ctx, mailbox, m.Raw)
	if err != nil {
		return "", &NotFiledError{err}
	}
	return folder, nil
}

// File saves a copy of a sent message in the sent folder, which it returns. The
// folder is "" where the server saves its own copy.
func File(ctx context.Context, mailbox Mailbox, raw []byte) (string, error) {
	if files, err := mailbox.FilesSentMail(ctx); err != nil || files {
		return "", err
	}
	folders, err := mailbox.Folders(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(folders, func(f mail.Folder) bool { return f.Role == mail.RoleSent })
	if i < 0 {
		return "", errors.New("there is no sent folder; name one with folders.roles = { sent = \"...\" }")
	}
	return folders[i].Name, mailbox.Append(ctx, folders[i].Name, raw, mail.Seen)
}

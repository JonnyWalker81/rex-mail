// Package send takes a draft the rest of the way: it reads what the draft
// attaches, builds the message, sends it and files the copy.
package send

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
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
// attaches, and fetches the original only if a part of it goes along. account
// is the name of the one that mailbox reads.
func Prepare(ctx context.Context, mailbox mail.Backend, account string, d compose.Draft, now time.Time) (Message, error) {
	if err := d.Validate(); err != nil {
		return Message{}, err
	}
	files, err := attached(ctx, mailbox, account, d)
	if err != nil {
		return Message{}, err
	}
	raw, err := compose.Build(d, compose.NewStamp(d.From, now), files)
	if err != nil {
		return Message{}, err
	}
	return Message{From: d.From.Email, Recipients: d.Recipients(), Raw: raw}, nil
}

// Files is the content of what the draft attaches, as Prepare reads it.
func Files(ctx context.Context, mailbox mail.Backend, account string, d compose.Draft) ([]compose.File, error) {
	return attached(ctx, mailbox, account, d)
}

func attached(ctx context.Context, mailbox mail.Backend, account string, d compose.Draft) ([]compose.File, error) {
	var original *render.Mail
	var files []compose.File
	for _, a := range d.Attachments {
		if a.Path != "" {
			file, err := readFile(a)
			if err != nil {
				return nil, fmt.Errorf("attachment: %w", err)
			}
			files = append(files, file)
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
		files = append(files, compose.File{Name: part.Name, Type: part.Type, Data: original.AttachmentData(i)})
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

func readFile(a compose.Attachment) (compose.File, error) {
	// A device or a pipe could be read for ever.
	info, err := os.Stat(a.Path)
	if err != nil {
		return compose.File{}, err
	}
	if !info.Mode().IsRegular() {
		return compose.File{}, fmt.Errorf("%s is not a file", a.Path)
	}
	data, err := os.ReadFile(a.Path)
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

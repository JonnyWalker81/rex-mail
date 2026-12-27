package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	netmail "net/mail"
	"slices"
	"strings"
	"time"

	"rex-mail/internal/compose"
	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

// A quick reply is typed at a prompt that names its recipient, and goes without
// an editor or a review pane. What is typed is kept at once; the message that it
// answers is fetched when it is sent, so that it can wait while offline.

// quickOriginal is what a quick reply was written to and shown with.
type quickOriginal struct {
	Original mail.MessageID `json:"original"`
	To       string         `json:"to"` // as the prompt named it
}

// quickArgs is what the block method "quick_reply" takes.
type quickArgs struct {
	Account     string `json:"account"`
	Folder      string `json:"folder"`
	UIDValidity uint32 `json:"uidvalidity"`
	UID         uint32 `json:"uid"`
	To          string `json:"to"`
	Subject     string `json:"subject"`
	Text        string `json:"text"`
}

// replyTo is the reply to a message, and whom the prompt names.
func replyTo(ctx context.Context, account config.Account, id mail.MessageID, raw []byte) (compose.Draft, string, error) {
	original, err := compose.ParseOriginal(ctx, id, raw)
	if err != nil {
		return compose.Draft{}, "", err
	}
	draft := compose.Reply(original, account.From, []string{account.Email, account.From.Email})
	if original.UnusableSender || len(draft.To) == 0 {
		return compose.Draft{}, "", errors.New("the sender's address cannot be used; answer with r and check who it goes to")
	}
	draft.OriginalAccount = account.Name
	return draft, term.Clean(strings.Join(formatted(draft.To...), ", "), ' '), nil
}

func sendingAccount(file, name string) (config.Account, []config.Account, int, error) {
	accounts, err := config.Load(file)
	if err != nil {
		return config.Account{}, nil, 0, err
	}
	i := slices.IndexFunc(accounts, func(a config.Account) bool { return a.Name == name })
	switch {
	case i < 0:
		return config.Account{}, nil, 0, fmt.Errorf("there is no account %q", name)
	case accounts[i].SMTP == nil:
		return config.Account{}, nil, 0, fmt.Errorf("account %q cannot send: it has no smtp settings in %s", name, file)
	}
	return accounts[i], accounts, i, nil
}

// quickReply queues what was typed.
func (b *mailBackend) quickReply(block string, in quickArgs) error {
	account, _, _, err := sendingAccount(b.file, in.Account)
	if err != nil {
		return err
	}
	if strings.TrimSpace(in.Text) == "" {
		return nil
	}
	to, err := netmail.ParseAddressList(in.To)
	if err != nil {
		return errors.New("there is nobody to send it to")
	}
	draft := compose.Draft{From: account.From, Subject: in.Subject, Body: strings.TrimRight(in.Text, "\n") + "\n"}
	for _, a := range to {
		draft.To = append(draft.To, mail.Address{Name: a.Name, Email: a.Address})
	}
	if err := draft.Validate(); err != nil {
		return err
	}
	id := mail.MessageID{Folder: in.Folder, UIDValidity: in.UIDValidity, UID: in.UID}
	record := &draftRecord{
		Config: b.file, Account: account.Name, Identity: signsIn(account), Block: block,
		Answers: &id, Quick: &quickOriginal{Original: id, To: in.To},
	}
	return b.shared.outbox.createQueued(record, draft.Text())
}

var errRecipientChanged = errors.New("the reply would not go to whom the prompt named: check the recipient")

// completeQuick adds to a quick reply what it takes from the message answered:
// the thread it belongs to and the quote.
func (o *outbox) completeQuick(ctx context.Context, r draftRecord, account config.Account, mailbox mail.Backend) error {
	message, err := mailbox.Fetch(ctx, r.Quick.Original)
	if err != nil {
		return err
	}
	reply, to, err := replyTo(ctx, account, r.Quick.Original, message.Raw)
	if err != nil {
		return err
	}
	text, err := o.store.text(r.ID)
	if err != nil {
		return err
	}
	draft, err := compose.ParseText(text)
	if err != nil {
		return err
	}
	draft.InReplyTo, draft.References = reply.InReplyTo, reply.References
	draft.Body = strings.TrimRight(draft.Body, "\n") + reply.Body + "\n"
	changed := to != r.Quick.To
	if changed {
		draft.To = reply.To
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	current := o.find(r.ID)
	if current == nil || current.State != stateQueued {
		return errTakenBack
	}
	if err := o.store.writeText(r.ID, draft.Text()); err != nil {
		return err
	}
	if err := o.update(current, func(r *draftRecord) { r.Quick = nil }); err != nil {
		return err
	}
	if changed {
		return errRecipientChanged
	}
	return nil
}

var errTakenBack = errors.New("taken back")

// createQueued keeps a draft that is to be sent without review, after the time
// in which it can be taken back.
func (o *outbox) createQueued(r *draftRecord, text string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.store == "" {
		return errNoStateDir
	}
	r.State, r.Created = stateQueued, time.Now()
	r.NotBefore = r.Created.Add(o.settings(r).Undo)
	if err := o.store.create(r, text); err != nil {
		return err
	}
	o.drafts = append(o.drafts, r)
	o.publish()
	o.poke()
	return nil
}

// replyInfo prints whom a quick reply to a message would go to, for the prompt.
func replyInfo(w io.Writer, path, name string, id mail.MessageID, asJSON bool) error {
	if path == "" {
		var err error
		if path, err = config.DefaultPath(); err != nil {
			return err
		}
	}
	account, accounts, i, err := sendingAccount(path, name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	conn := (&connections{}).to(path, accounts, i)
	defer conn.backend.Close()
	message, err := conn.backend.Fetch(ctx, id) // marks nothing read
	if err != nil {
		return err
	}
	draft, to, err := replyTo(ctx, account, id, message.Raw)
	if err != nil {
		return err
	}
	out := struct {
		To      string `json:"to"`
		Subject string `json:"subject"`
	}{to, term.Clean(draft.Subject, ' ')}
	if asJSON {
		return json.NewEncoder(w).Encode(out)
	}
	_, err = fmt.Fprintf(w, "%s\t%s\n", out.To, out.Subject)
	return err
}

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"rex-mail/internal/compose"
	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/smtp"
	"rex-mail/internal/send"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// Sending, one message at a time.
//
// One rex-mail at a time sends, the one that has the lock on the drafts. A draft
// is claimed and marked sending, on disk, before the server is spoken to, and sent
// as soon as the server has taken it. So a restart finds either a message that
// may have gone, which only the user sends again, or one that has, of which
// only the copy and the flag are left to do.

const sendDeadline = 20 * time.Minute

// Messages for the user about a draft that did not go.
const (
	mayHaveGone = "The server did not say whether it took the message. It may have been sent: check before you send it again, for that may send it twice."
	interrupted = "rex-mail stopped before this was sent. Press y to send it."
	stopped     = "rex-mail stopped while sending this. It may have been sent: check before you send it again, for that may send it twice."
)

var errAccountChanged = errors.New("the account that this was written from is no longer set up as it was")

// account is the account of a draft, as the config file has it now, and the
// connection to its mail. It is that of the draft and of no block.
func (o *outbox) account(r draftRecord) (config.Account, send.Mailbox, error) {
	accounts, err := config.Load(r.Config)
	if err != nil {
		return config.Account{}, nil, err
	}
	i := slices.IndexFunc(accounts, func(a config.Account) bool { return a.Name == r.Account })
	if i < 0 || signsIn(accounts[i]) != r.Identity {
		return config.Account{}, nil, errAccountChanged
	}
	conn := o.conns.to(r.Config, accounts, i)
	backend, ok := conn.backend.(send.Mailbox)
	if !ok {
		return config.Account{}, nil, errors.New("the account cannot file mail")
	}
	return accounts[i], mailbox{backend, conn}, nil
}

// run sends what is due until the outbox is closed.
func (o *outbox) run(stop <-chan struct{}) {
	for {
		id, wait := o.next()
		if id != "" {
			o.deliver(id)
			continue
		}
		select {
		case <-o.wake:
		case <-time.After(wait):
			o.tick()
		case <-stop:
			return
		}
	}
}

// next is a draft that is due, or else how long until one might be.
func (o *outbox) next() (id string, wait time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	wait = time.Hour
	now := time.Now()
	for _, r := range o.drafts {
		if r.State != stateQueued && r.State != stateSent || r.Stuck {
			continue
		}
		left := r.NotBefore.Sub(now)
		if left <= 0 {
			return r.ID, 0
		}
		if o.counting(r) {
			left = min(left, time.Second)
		}
		wait = min(wait, left)
	}
	return "", wait
}

// counting reports whether a send can still be taken back.
func (o *outbox) counting(r *draftRecord) bool {
	return r.State == stateQueued && r.Attempts == 0 && time.Now().Before(r.NotBefore)
}

// tick brings the countdown on the screens up to date.
func (o *outbox) tick() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if slices.ContainsFunc(o.drafts, o.counting) {
		o.publish()
	}
}

func (o *outbox) poke() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// deliver does what is left to do for a draft that is due.
func (o *outbox) deliver(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), sendDeadline)
	defer cancel()
	r, ok := o.snapshot(id)
	if !ok {
		return
	}
	account, mailbox, err := o.account(r)
	if err != nil {
		o.failed(id, err)
		return
	}
	if r.State == stateQueued {
		if !o.submit(ctx, r, account) {
			return
		}
		if r, ok = o.snapshot(id); !ok {
			return
		}
	}
	o.finish(ctx, r, mailbox)
}

func (o *outbox) snapshot(id string) (draftRecord, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil {
		return draftRecord{}, false
	}
	return *r, true
}

// change changes a draft that is still in the state named, and tells the
// blocks.
func (o *outbox) change(id string, from draftState, change func(*draftRecord)) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != from {
		return false, nil
	}
	if err := o.update(r, change); err != nil {
		return false, err
	}
	o.publish()
	return true, nil
}

// claim takes a queued draft that is due for sending, and returns what to send. A
// draft that is not due any more, for it was taken back, is no error and no
// message.
func (o *outbox) claim(id string) (*builtMessage, []byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State != stateQueued || time.Now().Before(r.NotBefore) {
		return nil, nil, nil
	}
	if r.Built == nil {
		return nil, nil, errors.New("there is no record of what was to be sent")
	}
	if err := o.writable(); err != nil {
		return nil, nil, err
	}
	if err := o.store.claim(id); err != nil {
		return nil, nil, err
	}
	raw, err := o.store.claimed(id, r.Built.Digest)
	if err != nil {
		return nil, nil, err
	}
	// Without the mark on disk a crash could send it twice.
	if err := o.update(r, func(r *draftRecord) { r.State = stateSending }); err != nil {
		return nil, nil, err
	}
	o.publish()
	return r.Built, raw, nil
}

// submit hands a queued draft to the server, and reports whether it was taken.
func (o *outbox) submit(ctx context.Context, r draftRecord, account config.Account) bool {
	built, raw, err := o.claim(r.ID)
	if err != nil {
		o.failed(r.ID, err)
		return false
	}
	if built == nil {
		return false
	}
	envelope, tlsConfig := built.Content.Envelope, o.tlsConfig()
	if err := smtp.Send(ctx, account, tlsConfig, envelope.From.Email, envelope.Recipients(), raw); err != nil {
		o.failed(r.ID, err)
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if current := o.find(r.ID); current != nil {
		if err := o.update(current, func(r *draftRecord) { r.State, r.Problem = stateSent, "" }); err != nil {
			// The disk still says sending, which is never sent again by itself.
			o.log.Printf("draft %s: sent, and that could not be recorded: %v", r.ID, err)
			current.State = stateSent
		}
		o.publish()
	}
	return true
}

// finish files the copy of a sent message, flags the one it answers, and
// removes the draft.
func (o *outbox) finish(ctx context.Context, r draftRecord, mailbox send.Mailbox) {
	if r.Built == nil {
		o.failed(r.ID, errors.New("there is no record of what was sent"))
		return
	}
	raw, err := o.store.claimed(r.ID, r.Built.Digest)
	if err != nil {
		o.failed(r.ID, err)
		return
	}
	if !r.Filed {
		if _, err := send.File(ctx, mailbox, raw); err != nil {
			o.failed(r.ID, &send.NotFiledError{Err: err})
			return
		}
		if _, err := o.change(r.ID, stateSent, func(r *draftRecord) { r.Filed = true }); err != nil {
			o.log.Printf("draft %s: %v", r.ID, err)
		}
	}
	if r.Replaces != nil {
		if err := removeCopy(ctx, mailbox, *r.Replaces); errors.Is(err, mail.ErrOffline) {
			o.failed(r.ID, &send.NotFiledError{Err: err})
			return
		} else if err != nil {
			o.log.Printf("draft %s: its copy in the drafts folder stays: %v", r.ID, err)
		}
	}
	if r.Answers != nil {
		if err := mailbox.SetFlags(ctx, []mail.MessageID{*r.Answers}, mail.Answered, 0); errors.Is(err, mail.ErrOffline) {
			o.failed(r.ID, &send.NotFiledError{Err: err})
			return
		} else if err != nil {
			o.log.Printf("draft %s: the message answered is not flagged: %v", r.ID, err)
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	current := o.find(r.ID)
	if current == nil {
		return
	}
	if err := o.drop(current); err != nil {
		o.log.Printf("draft %s: %v", r.ID, err)
		current.Stuck = true
	}
	o.publish()
	o.tell(r.Block, ui.Noted{Text: "Sent to " + ui.NameRecipients(r.Built.Content.Envelope.Recipients(), promptWidth) + "."})
}

// removeCopy removes the copy of a draft that has been replaced. One that is
// gone already is no failure.
func removeCopy(ctx context.Context, mailbox mail.Backend, id mail.MessageID) error {
	if err := mailbox.Remove(ctx, id); !errors.Is(err, mail.ErrNotFound) {
		return err
	}
	return nil
}

// save puts a draft in the drafts folder of its account, in place of the copy
// it was opened from, and drops it here.
func (o *outbox) save(id string) error {
	r, ok := o.snapshot(id)
	if !ok || r.State != stateReview && r.State != stateQueued {
		return errors.New("that draft cannot be saved now")
	}
	if ok, err := o.change(id, r.State, func(r *draftRecord) { r.State, r.Built = stateSaving, nil }); !ok {
		return errors.Join(errors.New("that draft cannot be saved now"), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	err := o.appendDraft(ctx, r)

	o.mu.Lock()
	defer o.mu.Unlock()
	current := o.find(id)
	if current == nil {
		return err
	}
	if err != nil {
		problem := "Not saved: " + term.Clean(err.Error(), ' ')
		if errors.Is(err, mail.ErrOffline) {
			problem = "Not saved: cannot reach the server. The draft is kept here."
		}
		if err := o.update(current, func(r *draftRecord) { r.State, r.Problem = stateReview, problem }); err != nil {
			current.State, current.Problem = stateReview, problem
		}
		o.publish()
		o.tell(current.Block, ui.Noted{Text: problem})
		return nil
	}
	if err := o.drop(current); err != nil {
		return err
	}
	o.publish()
	o.tell(r.Block, ui.Noted{Text: "Saved to the drafts folder."})
	return nil
}

func (o *outbox) appendDraft(ctx context.Context, r draftRecord) error {
	account, mailbox, err := o.account(r)
	if err != nil {
		return err
	}
	text, err := o.store.text(r.ID)
	if err != nil {
		return err
	}
	draft, err := parseDraft(text)
	if err != nil {
		return err
	}
	files, err := send.Files(ctx, mailbox, account.Name, draft, o.settings(&r).MaxAttachments)
	if err != nil {
		return err
	}
	raw, err := compose.BuildDraft(draft, compose.NewStamp(draft.From, time.Now()), files)
	if err != nil {
		return err
	}
	folders, err := mailbox.FolderNames(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(folders, func(f mail.Folder) bool { return f.Role == mail.RoleDrafts })
	if i < 0 {
		return errors.New(`there is no drafts folder; name one with folders.roles = { drafts = "..." }`)
	}
	if err := mailbox.Append(ctx, folders[i].Name, raw, mail.Draft|mail.Seen); err != nil {
		return err
	}
	// The new copy is there, so the old one can go.
	if r.Replaces != nil {
		if err := removeCopy(ctx, mailbox, *r.Replaces); err != nil {
			o.log.Printf("draft %s: its old copy in the drafts folder stays: %v", r.ID, err)
		}
	}
	return nil
}

// backoff is how long to leave a server alone after failing to reach it a
// number of times.
func (o *outbox) backoff(attempts int) time.Duration {
	return min(o.retry<<min(attempts-1, 10), o.longest)
}

// failed records why a draft did not go, and what happens to it now. A draft
// that may be with the server is never sent again by itself.
func (o *outbox) failed(id string, err error) {
	var unfiled *send.NotFiledError
	offline := errors.Is(err, mail.ErrOffline)

	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.find(id)
	if r == nil || r.State == stateReview || r.State == stateEditing {
		return
	}
	// Errors can quote addresses, so the log says only what became of it.
	sent := r.State == stateSent
	o.log.Printf("draft %s: failed while %s", id, r.State)
	since := r.Deferred
	var deferred *smtp.DeferredError
	if errors.As(err, &deferred) {
		if since.IsZero() {
			since = time.Now()
		}
		if time.Since(since) >= o.giveUp {
			offline = false
			err = fmt.Errorf("The server has refused it since %s, and now said: %s", since.Format("Jan 2 15:04"), deferred.Said)
		}
	}
	if offline && r.State == stateSending {
		if err := o.store.unclaim(id); err != nil {
			offline = false
		}
	}
	note := ""
	change := func(r *draftRecord) {
		switch {
		case offline:
			r.Attempts++
			r.NotBefore = time.Now().Add(o.backoff(r.Attempts))
			r.Deferred = since
			switch {
			case sent:
				r.Problem = "Sent. The copy waits for the mail server."
			case deferred != nil:
				r.State, r.Problem = stateQueued, "The server does not take it yet, so it is tried again. It said: "+deferred.Said
			default:
				r.State, r.Problem = stateQueued, "Cannot reach the server. It is sent when it can be."
			}
			note = r.Problem
		case sent:
			cause := err
			if errors.As(err, &unfiled) {
				cause = unfiled.Err
			}
			r.Stuck, r.Problem = true, "Sent, but no copy was saved: "+term.Clean(cause.Error(), ' ')
			note = r.Problem
		default:
			r.State, r.Built, r.Problem = stateReview, nil, whyNot(err, r.Account)
			note = "Not sent. " + r.Problem
		}
	}
	if saveErr := o.update(r, change); saveErr != nil {
		o.log.Printf("draft %s: %v", id, saveErr)
		change(r)
	}
	o.publish()
	if r.State == stateReview {
		o.offer(r, note)
		return
	}
	o.tell(r.Block, ui.Noted{Text: note})
}

// whyNot is an error of sending in words for the user.
func whyNot(err error, account string) string {
	switch {
	case errors.Is(err, mail.ErrUnconfirmed):
		return mayHaveGone
	case errors.Is(err, mail.ErrAuth):
		return fmt.Sprintf("Sign-in failed. Check the password of account %q.", term.Clean(account, ' '))
	case errors.Is(err, mail.ErrTooLarge):
		return "The message is too large for the server."
	}
	// A refused recipient is named by the error.
	return term.Clean(err.Error(), ' ')
}

package main

import (
	"context"
	"fmt"
	"strings"

	"rex-mail/internal/compose"
	"rex-mail/internal/mail"
	"rex-mail/internal/render"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

func formatted(list ...mail.Address) []string {
	var out []string
	for _, a := range list {
		if a.Email != "" {
			out = append(out, mail.FormatAddress(a))
		}
	}
	return out
}

// compose starts a draft from the account that the block shows, about the
// message that the command names. The epoch in the command's IDs keeps it from
// being started on another account than the user saw.
func (b *mailBackend) compose(ctx context.Context, cmd ui.Compose) (ui.Msg, error) {
	account := b.conn.account
	if account.SMTP == nil {
		return ui.Noted{Text: fmt.Sprintf("Account %q cannot send: it has no smtp settings in %s.", term.Clean(account.Name, ' '), b.file)}, nil
	}
	record := &draftRecord{Config: b.file, Account: account.Name, Identity: signsIn(account)}
	var draft compose.Draft
	if cmd.Kind == ui.ComposeNew {
		if cmd.Folder != "" {
			if _, err := b.epoch.folder(cmd.Folder); err != nil {
				return nil, err
			}
		}
		draft = compose.New(account.From)
	} else {
		id, err := b.epoch.message(cmd.Folder, cmd.ID)
		if err != nil {
			return nil, err
		}
		message, err := b.conn.backend.Fetch(ctx, id)
		if err != nil {
			return nil, err
		}
		if cmd.Kind == ui.ComposeContinue {
			var incomplete bool
			if draft, incomplete, err = compose.ParseSaved(ctx, id, message.Raw); err != nil {
				return nil, err
			}
			if draft.From.Email == "" {
				draft.From = account.From
			}
			if incomplete {
				record.Warning = "A recipient of the saved draft could not be read and is left out."
			}
			record.Replaces = &id
			if record.Sizes, err = partSizes(message.Raw); err != nil {
				return nil, err
			}
			return b.newDraft(record, draft)
		}
		original, err := compose.ParseOriginal(ctx, id, message.Raw)
		if err != nil {
			return nil, err
		}
		if original.UnusableSender && (cmd.Kind == ui.ComposeReply || cmd.Kind == ui.ComposeReplyAll) {
			record.Warning = "The sender's address could not be used. Check who this goes to."
		}
		switch cmd.Kind {
		case ui.ComposeReply:
			draft, record.Answers = compose.Reply(original, account.From, account.Own()), &id
			if cmd.Text != "" {
				return b.quickDraft(record, draft, cmd.Text)
			}
		case ui.ComposeReplyAll:
			draft, record.Answers = compose.ReplyAll(original, account.From, account.Own()), &id
		case ui.ComposeForward:
			draft = compose.Forward(original, account.From)
			if record.Sizes, err = partSizes(message.Raw); err != nil {
				return nil, err
			}
		}
	}
	return b.newDraft(record, draft)
}

// newDraft keeps a draft that is to be edited next.
func (b *mailBackend) newDraft(record *draftRecord, draft compose.Draft) (ui.Msg, error) {
	if draft.Original != nil {
		draft.OriginalAccount = record.Account
	}
	record.Template = draft.Text()
	id, err := b.shared.outbox.create(record, record.Template)
	if err != nil {
		return nil, err
	}
	return ui.DraftMade{ID: id}, nil
}

// quickDraft keeps a reply that says text, for the user to review.
func (b *mailBackend) quickDraft(record *draftRecord, draft compose.Draft, text string) (ui.Msg, error) {
	draft.OriginalAccount = record.Account
	draft.Body = strings.TrimRight(text, "\n") + draft.Body
	id, err := b.shared.outbox.create(record, draft.Text())
	if err != nil {
		return nil, err
	}
	return ui.ShowDraft{ID: id}, nil
}

// partSizes is the size of each attachment of a message, by its part number.
func partSizes(raw []byte) (map[int]int, error) {
	parsed, err := render.Parse(raw)
	if err != nil {
		return nil, err
	}
	out := map[int]int{}
	for i := range parsed.Attachments {
		out[i+1] = len(parsed.AttachmentData(i))
	}
	return out, nil
}

// draft does what the user asked of a draft. It does not wait for the mail
// server.
func (b *mailBackend) draft(block string, cmd ui.DraftDo) error {
	switch cmd.Act {
	case ui.DraftEdit:
		return b.shared.outbox.edit(cmd.ID, block)
	case ui.DraftAttach:
		return b.shared.outbox.attach(cmd.ID, cmd.Path)
	case ui.DraftDetach:
		return b.shared.outbox.detach(cmd.ID, cmd.Index)
	case ui.DraftSave:
		return b.shared.outbox.save(cmd.ID)
	case ui.DraftSend:
		return b.shared.outbox.send(cmd.ID, block, cmd.Rev)
	case ui.DraftSendNow:
		return b.shared.outbox.sendNow(cmd.ID)
	case ui.DraftCheck:
		b.shared.outbox.check(cmd.ID)
		return nil
	case ui.DraftReread:
		return b.shared.outbox.reread(cmd.ID)
	case ui.DraftUndo:
		return b.shared.outbox.undo(cmd.ID)
	case ui.DraftDiscard:
		return b.shared.outbox.discard(cmd.ID)
	}
	return fmt.Errorf("no such action on a draft: %v", cmd.Act)
}

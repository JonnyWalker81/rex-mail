package main

import (
	"context"
	"fmt"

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
		original, err := compose.ParseOriginal(ctx, id, message.Raw)
		if err != nil {
			return nil, err
		}
		own := []string{account.Email, account.From.Email}
		record.UnusableSender = original.UnusableSender && cmd.Kind != ui.ComposeForward
		switch cmd.Kind {
		case ui.ComposeReply:
			draft, record.Answers = compose.Reply(original, account.From, own), &id
		case ui.ComposeReplyAll:
			draft, record.Answers = compose.ReplyAll(original, account.From, own), &id
		case ui.ComposeForward:
			draft = compose.Forward(original, account.From)
			if record.Sizes, err = partSizes(message.Raw); err != nil {
				return nil, err
			}
		}
	}
	if draft.Original != nil {
		draft.OriginalAccount = account.Name
	}
	id, err := b.shared.outbox.create(record, draft.Text())
	if err != nil {
		return nil, err
	}
	return ui.DraftMade{ID: id}, nil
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
	case ui.DraftSend:
		return b.shared.outbox.send(cmd.ID)
	case ui.DraftUndo:
		return b.shared.outbox.undo(cmd.ID)
	case ui.DraftDiscard:
		return b.shared.outbox.discard(cmd.ID)
	}
	return fmt.Errorf("no such action on a draft: %v", cmd.Act)
}

package main

import (
	"context"

	"rex-mail/internal/mail"
	"rex-mail/internal/send"
)

// mailbox is an account's mail for the outbox, over the connections that the
// blocks have. What the outbox changes becomes part of what is known, and the
// blocks that show the folder hear of it at once: not every folder is watched,
// and not every server tells of a change by itself.
type mailbox struct {
	send.Mailbox
	conn *connection
}

func (m mailbox) Fetch(ctx context.Context, id mail.MessageID) (mail.Message, error) {
	return m.conn.fetch(ctx, id)
}

func (m mailbox) Append(ctx context.Context, folder string, message []byte, flags mail.Flags) error {
	err := m.conn.known.changing(func() error { return m.Mailbox.Append(ctx, folder, message, flags) },
		func(k *known) { delete(k.lists, folder) }) // it lacks the message, whose UID is not known
	if err == nil {
		m.conn.tell(folder, mail.Arrived{Count: 1})
	}
	return err
}

func (m mailbox) Remove(ctx context.Context, id mail.MessageID) error {
	err := m.conn.known.change(func() error { return m.Mailbox.Remove(ctx, id) },
		[]mail.MessageID{id}, func(*mail.Summary) bool { return false })
	if err == nil {
		m.conn.tell(id.Folder, mail.Expunged{})
	}
	return err
}

func (m mailbox) SetFlags(ctx context.Context, ids []mail.MessageID, add, remove mail.Flags) error {
	if err := m.conn.setFlags(ctx, ids, add, remove); err != nil {
		return err
	}
	for _, id := range ids {
		if flags, ok := m.conn.known.flags(id); ok {
			m.conn.tell(id.Folder, mail.FlagsChanged{ID: id, Flags: flags})
		}
	}
	return nil
}

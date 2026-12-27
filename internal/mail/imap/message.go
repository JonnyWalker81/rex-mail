package imap

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
)

var _ mail.Backend = (*Backend)(nil)

var errNoText = errors.New("sent the message without its text")

// Fetch returns a whole message. It does not mark it Seen.
func (b *Backend) Fetch(ctx context.Context, id mail.MessageID) (mail.Message, error) {
	var message mail.Message
	err := b.do(ctx, func(client *imapclient.Client) error {
		// On the wire 0 means "*", the newest message.
		if id.UID == 0 {
			return fmt.Errorf("%w: message 0 in %q", mail.ErrNotFound, id.Folder)
		}
		defer b.stage(ctx, "%s to send the message", b.account.Host)()
		whole := &imap.FetchItemBodySection{Peek: true}
		items := summaryItems()
		items.BodySection = []*imap.FetchItemBodySection{whole}
		// Both are sent at once. Reading changes nothing, so what the folder
		// turns out to be can be checked afterwards.
		selecting := client.Select(id.Folder, &imap.SelectOptions{ReadOnly: true})
		fetching := client.Fetch(imap.UIDSetNum(imap.UID(id.UID)), items)
		folder, err := selected(id.Folder, selecting)
		found, fetchErr := fetching.Collect()
		if err := cmp.Or(err, fetchErr); err != nil {
			return err
		}
		if folder.UIDValidity != id.UIDValidity {
			return fmt.Errorf("%w: %q", mail.ErrStale, id.Folder)
		}
		if len(found) == 0 {
			return fmt.Errorf("%w: message %d in %q", mail.ErrNotFound, id.UID, id.Folder)
		}
		hasText := func(m *imapclient.FetchMessageBuffer) bool { return len(m.FindBodySection(whole)) > 0 }
		if !hasText(found[0]) {
			found, err = fetchWhole(client, imap.UIDSetNum(imap.UID(id.UID)), items, hasText)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return fmt.Errorf("%w: message %d in %q", mail.ErrNotFound, id.UID, id.Folder)
			}
			if !hasText(found[0]) {
				return fmt.Errorf("%s %w", b.account.Host, errNoText)
			}
		}
		message = mail.Message{Summary: summary(id, found[0]), Raw: found[0].FindBodySection(whole)}
		return nil
	})
	if err != nil {
		return mail.Message{}, err
	}
	return message, nil
}

// fetchWhole asks for items until every answer is whole, three times at most.
// A change of flags that the server tells of by itself can be taken for the
// answer, and imapclient then drops the real one.
func fetchWhole(client *imapclient.Client, which imap.NumSet, items *imap.FetchOptions, whole func(*imapclient.FetchMessageBuffer) bool) ([]*imapclient.FetchMessageBuffer, error) {
	for tries := 1; ; tries++ {
		messages, err := client.Fetch(which, items).Collect()
		if err != nil {
			return nil, err
		}
		if tries == 3 || !slices.ContainsFunc(messages, func(m *imapclient.FetchMessageBuffer) bool { return !whole(m) }) {
			return messages, nil
		}
	}
}

// SetFlags adds and then removes flags.
func (b *Backend) SetFlags(ctx context.Context, ids []mail.MessageID, add, remove mail.Flags) error {
	return b.change(ctx, ids, func(client *imapclient.Client, uids imap.UIDSet) error {
		if err := store(client, uids, imap.StoreFlagsAdd, add); err != nil {
			return err
		}
		return store(client, uids, imap.StoreFlagsDel, remove)
	})
}

// Move puts the message in dest. On a server with neither MOVE nor UIDPLUS the
// original stays behind, marked Deleted.
func (b *Backend) Move(ctx context.Context, id mail.MessageID, dest string) error {
	return b.change(ctx, []mail.MessageID{id}, func(client *imapclient.Client, uids imap.UIDSet) error {
		if client.Caps().Has(imap.CapMove) {
			_, err := client.Move(uids, dest).Wait()
			return missing(err)
		}
		if err := copyThenDelete(client, uids, dest); err != nil {
			return unrepeatable{err}
		}
		return nil
	})
}

// Remove deletes one message, and no other that is marked Deleted.
func (b *Backend) Remove(ctx context.Context, id mail.MessageID) error {
	return b.change(ctx, []mail.MessageID{id}, func(client *imapclient.Client, uids imap.UIDSet) error {
		if err := store(client, uids, imap.StoreFlagsAdd, mail.Deleted); err != nil {
			return err
		}
		if !client.Caps().Has(imap.CapUIDPlus) {
			return nil
		}
		return client.UIDExpunge(uids).Close()
	})
}

// Append adds a message to folder. A large one takes long to send, so it is kept
// out of the way of other calls.
func (b *Backend) Append(ctx context.Context, folder string, message []byte, flags mail.Flags) error {
	return b.aside(func(l *lane) error { return b.append(ctx, l, folder, message, flags) })
}

func (b *Backend) append(ctx context.Context, l *lane, folder string, message []byte, flags mail.Flags) error {
	return b.on(ctx, l, b.timing.silence, func(s *session) error {
		client := s.client
		// A connection that died while idle shows here, where reconnecting
		// cannot file the message twice.
		if err := client.Noop().Wait(); err != nil {
			return err
		}
		command := client.Append(folder, int64(len(message)), &imap.AppendOptions{Flags: flagList(flags)})
		_, writeErr := command.Write(message)
		closeErr := command.Close()
		// The server's refusal says more than the failed write that it causes.
		if _, err := command.Wait(); err != nil {
			return unrepeatable{missing(err)}
		}
		if err := errors.Join(writeErr, closeErr); err != nil {
			return unrepeatable{err}
		}
		return nil
	})
}

// FilesSentMail reports whether the server keeps a copy of what is sent
// without being asked, as Gmail does.
func (b *Backend) FilesSentMail(ctx context.Context) (bool, error) {
	var files bool
	err := b.do(ctx, func(client *imapclient.Client) error {
		files = client.Caps().Has(capGmail)
		return nil
	})
	return files, err
}

// copyThenDelete is MOVE for servers without it. imapclient has its own
// fallback, but that runs a plain EXPUNGE, which removes every message marked
// Deleted and not only the moved ones.
func copyThenDelete(client *imapclient.Client, uids imap.UIDSet, dest string) error {
	if _, err := client.Copy(uids, dest).Wait(); err != nil {
		return missing(err)
	}
	// Seen too, so that the folder's count of unread messages drops.
	if err := store(client, uids, imap.StoreFlagsAdd, mail.Deleted|mail.Seen); err != nil {
		return err
	}
	if !client.Caps().Has(imap.CapUIDPlus) {
		return nil
	}
	return client.UIDExpunge(uids).Close()
}

func flagList(flags mail.Flags) []imap.Flag {
	var names []imap.Flag
	for _, f := range flagNames {
		if flags.Has(f.flag) {
			names = append(names, f.name)
		}
	}
	return names
}

func store(client *imapclient.Client, uids imap.UIDSet, op imap.StoreFlagsOp, flags mail.Flags) error {
	names := flagList(flags)
	if len(names) == 0 {
		return nil
	}
	return client.Store(uids, &imap.StoreFlags{Op: op, Silent: true, Flags: names}, nil).Close()
}

// change runs op with the message's folder selected for writing.
func (b *Backend) change(ctx context.Context, ids []mail.MessageID, op func(*imapclient.Client, imap.UIDSet) error) error {
	return b.do(ctx, func(client *imapclient.Client) error {
		uids, err := selectMessage(client, ids[0])
		if err != nil {
			return err
		}
		for _, id := range ids[1:] {
			if id.Folder != ids[0].Folder || id.UIDValidity != ids[0].UIDValidity {
				return fmt.Errorf("%w: %q", mail.ErrStale, id.Folder)
			}
			// 0 would mean the newest message, as in selectMessage.
			if id.UID == 0 {
				return fmt.Errorf("%w: message 0 in %q", mail.ErrNotFound, id.Folder)
			}
			uids.AddNum(imap.UID(id.UID))
		}
		return op(client, uids)
	})
}

// selectMessage selects the folder of id for writing and returns the set that
// names it.
func selectMessage(client *imapclient.Client, id mail.MessageID) (imap.UIDSet, error) {
	// On the wire 0 means "*", the newest message.
	if id.UID == 0 {
		return nil, fmt.Errorf("%w: message 0 in %q", mail.ErrNotFound, id.Folder)
	}
	selected, err := selectFolder(client, id.Folder, false)
	if err != nil {
		return nil, err
	}
	if selected.UIDValidity != id.UIDValidity {
		return nil, fmt.Errorf("%w: %q", mail.ErrStale, id.Folder)
	}
	return imap.UIDSetNum(imap.UID(id.UID)), nil
}

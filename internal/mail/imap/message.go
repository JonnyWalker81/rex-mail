package imap

import (
	"context"
	"fmt"
	"slices"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
)

var _ mail.Backend = (*Backend)(nil)

// Fetch returns a whole message. It does not mark it Seen.
func (b *Backend) Fetch(ctx context.Context, id mail.MessageID) (mail.Message, error) {
	groups, err := group([]mail.MessageID{id})
	if err != nil {
		return mail.Message{}, err
	}
	var message mail.Message
	err = b.do(ctx, func(client *imapclient.Client) error {
		if err := groups[0].selectIn(client, true); err != nil {
			return err
		}
		whole := &imap.FetchItemBodySection{Peek: true}
		items := summaryItems()
		items.BodySection = []*imap.FetchItemBodySection{whole}
		found, err := client.Fetch(groups[0].uids, items).Collect()
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf("%w: message %d in %q", mail.ErrNotFound, id.UID, id.Folder)
		}
		message = mail.Message{Summary: summary(id, found[0]), Raw: found[0].FindBodySection(whole)}
		return nil
	})
	if err != nil {
		return mail.Message{}, err
	}
	return message, nil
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

// Move puts the messages in dest. On a server with neither MOVE nor UIDPLUS
// the originals stay behind, marked Deleted.
func (b *Backend) Move(ctx context.Context, ids []mail.MessageID, dest string) error {
	return b.change(ctx, ids, func(client *imapclient.Client, uids imap.UIDSet) error {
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

// copyThenDelete is MOVE for servers without it. imapclient has its own
// fallback, but that runs a plain EXPUNGE, which removes every message marked
// Deleted and not only the moved ones.
func copyThenDelete(client *imapclient.Client, uids imap.UIDSet, dest string) error {
	if _, err := client.Copy(uids, dest).Wait(); err != nil {
		return missing(err)
	}
	if err := store(client, uids, imap.StoreFlagsAdd, mail.Deleted); err != nil {
		return err
	}
	if !client.Caps().Has(imap.CapUIDPlus) {
		return nil
	}
	return client.UIDExpunge(uids).Close()
}

func store(client *imapclient.Client, uids imap.UIDSet, op imap.StoreFlagsOp, flags mail.Flags) error {
	var names []imap.Flag
	for _, f := range flagNames {
		if flags.Has(f.flag) {
			names = append(names, f.name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return client.Store(uids, &imap.StoreFlags{Op: op, Silent: true, Flags: names}, nil).Close()
}

// change runs op once per folder, with that folder selected for writing. Each
// folder is retried on its own, so a reconnect never redoes a finished one.
func (b *Backend) change(ctx context.Context, ids []mail.MessageID, op func(*imapclient.Client, imap.UIDSet) error) error {
	groups, err := group(ids)
	if err != nil {
		return err
	}
	for _, g := range groups {
		err := b.do(ctx, func(client *imapclient.Client) error {
			if err := g.selectIn(client, false); err != nil {
				return err
			}
			return op(client, g.uids)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// uidGroup is the messages of one folder epoch, which one command can address.
type uidGroup struct {
	folder   string
	validity uint32
	uids     imap.UIDSet
}

func group(ids []mail.MessageID) ([]uidGroup, error) {
	var groups []uidGroup
	for _, id := range ids {
		// On the wire 0 means "*", the newest message.
		if id.UID == 0 {
			return nil, fmt.Errorf("%w: message 0 in %q", mail.ErrNotFound, id.Folder)
		}
		i := slices.IndexFunc(groups, func(g uidGroup) bool { return g.folder == id.Folder && g.validity == id.UIDValidity })
		if i < 0 {
			i = len(groups)
			groups = append(groups, uidGroup{folder: id.Folder, validity: id.UIDValidity})
		}
		groups[i].uids.AddNum(imap.UID(id.UID))
	}
	return groups, nil
}

func (g uidGroup) selectIn(client *imapclient.Client, readOnly bool) error {
	selected, err := selectFolder(client, g.folder, readOnly)
	if err != nil {
		return err
	}
	if selected.UIDValidity != g.validity {
		return fmt.Errorf("%w: %q", mail.ErrStale, g.folder)
	}
	return nil
}

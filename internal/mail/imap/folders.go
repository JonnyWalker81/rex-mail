package imap

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
)

// Folders lists the folders that can hold messages, with their counts.
func (b *Backend) Folders(ctx context.Context) ([]mail.Folder, error) {
	folders, err := b.folders(ctx, b.counts, true)
	if errors.Is(err, errFull) && b.counts != b.main {
		return b.folders(ctx, b.main, true)
	}
	return folders, err
}

// FolderNames is Folders without the counts, which take a server that has many
// folders a while.
func (b *Backend) FolderNames(ctx context.Context) ([]mail.Folder, error) {
	return b.folders(ctx, b.main, false)
}

func (b *Backend) folders(ctx context.Context, l *lane, counted bool) ([]mail.Folder, error) {
	var folders []mail.Folder
	err := b.on(ctx, l, b.timing.silence, func(s *session) error {
		client := s.client
		var options *imap.ListOptions
		if caps := client.Caps(); caps.Has(imap.CapSpecialUse) && caps.Has(imap.CapListExtended) {
			options = &imap.ListOptions{ReturnSpecialUse: true}
		}
		listed := b.stage(ctx, "%s to list the folders", b.account.Host)
		boxes, err := client.List("", "*", options).Collect()
		listed()
		if err != nil {
			return err
		}

		// Every STATUS is sent before any answer is read, so counting all the
		// folders costs about one round trip.
		folders = nil
		var counts []*imapclient.StatusCommand
		for _, box := range boxes {
			if slices.Contains(box.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(box.Attrs, imap.MailboxAttrNonExistent) {
				continue
			}
			if !b.account.Folders.Shows(box.Mailbox) {
				continue
			}
			folders = append(folders, mail.Folder{Name: box.Mailbox, Role: role(box)})
			if counted {
				counts = append(counts, client.Status(box.Mailbox, &imap.StatusOptions{NumMessages: true, NumUnseen: true}))
			}
		}
		if counted {
			defer b.stage(ctx, "%s to count the messages of %d folders", b.account.Host, len(counts))()
		}
		for i, command := range counts {
			status, err := command.Wait()
			if err != nil {
				return missing(err)
			}
			folders[i].Total = count(status.NumMessages)
			folders[i].Unread = count(status.NumUnseen)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	arrange(folders, b.account.Folders)
	return folders, nil
}

// arrange gives folders the roles, aliases and order that the account asks for.
func arrange(folders []mail.Folder, wanted config.Folders) {
	taken := map[mail.Role]bool{}
	for _, r := range wanted.Roles {
		taken[r] = true
	}
	for i := range folders {
		f := &folders[i]
		f.Alias = wanted.Aliases[f.Name]
		switch r, named := wanted.Roles[f.Name]; {
		// The folder of all mail is an archive already, and stays known as all
		// mail.
		case named && !(r == mail.RoleArchive && f.Role == mail.RoleAll):
			f.Role = r
		case !named && taken[f.Role]:
			f.Role = mail.RoleNone
		}
	}
	rank := func(f mail.Folder) int {
		if i := slices.Index(wanted.Order, f.Name); i >= 0 {
			return i
		}
		return len(wanted.Order)
	}
	slices.SortStableFunc(folders, func(a, b mail.Folder) int { return rank(a) - rank(b) })
}

func count(n *uint32) int {
	if n == nil {
		return 0
	}
	return int(*n)
}

var attrRoles = map[imap.MailboxAttr]mail.Role{
	imap.MailboxAttrAll:     mail.RoleAll,
	imap.MailboxAttrArchive: mail.RoleArchive,
	imap.MailboxAttrDrafts:  mail.RoleDrafts,
	imap.MailboxAttrFlagged: mail.RoleFlagged,
	imap.MailboxAttrJunk:    mail.RoleJunk,
	imap.MailboxAttrSent:    mail.RoleSent,
	imap.MailboxAttrTrash:   mail.RoleTrash,
}

// gmailRoles are the names under [Gmail]/, for an answer without SPECIAL-USE
// attributes.
var gmailRoles = map[string]mail.Role{
	"All Mail":  mail.RoleAll,
	"Bin":       mail.RoleTrash,
	"Drafts":    mail.RoleDrafts,
	"Sent Mail": mail.RoleSent,
	"Spam":      mail.RoleJunk,
	"Starred":   mail.RoleFlagged,
	"Trash":     mail.RoleTrash,
}

func role(box *imap.ListData) mail.Role {
	if strings.EqualFold(box.Mailbox, "INBOX") {
		return mail.RoleInbox
	}
	for _, attr := range box.Attrs {
		if r, ok := attrRoles[attr]; ok {
			return r
		}
	}
	for _, prefix := range []string{"[Gmail]/", "[Google Mail]/"} {
		if name, ok := strings.CutPrefix(box.Mailbox, prefix); ok {
			return gmailRoles[name]
		}
	}
	return mail.RoleNone
}

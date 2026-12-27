package imap

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
	"rex-mail/internal/stopwatch"
	"rex-mail/internal/term"
)

// List returns a page of folder, newest arrival first, and the number of
// messages in the folder, leaving out those marked \Deleted.
func (b *Backend) List(ctx context.Context, folder string, page mail.Page) ([]mail.Summary, int, error) {
	var summaries []mail.Summary
	var total int
	err := b.do(ctx, func(client *imapclient.Client) error {
		selected, err := selectFolder(client, folder, true)
		if err != nil {
			return err
		}
		searched := stopwatch.Start("search %q for what is not deleted", folder)
		found, err := client.UIDSearch(notDeleted(), nil).Wait()
		searched()
		if err != nil {
			return err
		}
		uids := found.AllUIDs()
		total = len(uids)
		summaries, err = pageOf(client, folder, selected.UIDValidity, uids, page)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return summaries, total, nil
}

// notDeleted matches what is still there to the reader. A message marked
// \Deleted waits to be expunged, which without UIDPLUS is left to the server,
// and a move without MOVE leaves its original so.
func notDeleted() *imap.SearchCriteria {
	return &imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagDeleted}}
}

// pageOf fetches the summaries of a page of uids, newest first. The uids are
// ascending, so the newest are at the end.
func pageOf(client *imapclient.Client, folder string, validity uint32, uids []imap.UID, page mail.Page) ([]mail.Summary, error) {
	end := max(len(uids)-max(page.Offset, 0), 0)
	start := max(end-max(page.Limit, 0), 0)
	if start == end {
		return nil, nil
	}
	fetched := stopwatch.Start("fetch %d rows of %q", end-start, folder)
	messages, err := client.Fetch(imap.UIDSetNum(uids[start:end]...), summaryItems()).Collect()
	fetched()
	if err != nil {
		return nil, err
	}
	var summaries []mail.Summary
	for _, m := range messages {
		id := mail.MessageID{Folder: folder, UIDValidity: validity, UID: uint32(m.UID)}
		summaries = append(summaries, summary(id, m))
	}
	slices.SortFunc(summaries, func(a, b mail.Summary) int { return cmp.Compare(b.ID.UID, a.ID.UID) })
	return summaries, nil
}

func summaryItems() *imap.FetchOptions {
	return &imap.FetchOptions{
		UID:           true,
		Envelope:      true,
		Flags:         true,
		InternalDate:  true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
	}
}

func summary(id mail.MessageID, m *imapclient.FetchMessageBuffer) mail.Summary {
	s := mail.Summary{ID: id, Date: m.InternalDate, Flags: flagSet(m.Flags)}
	if envelope := m.Envelope; envelope != nil {
		s.Subject = term.Clean(envelope.Subject, 0)
		s.From = addresses(envelope.From)
		if !envelope.Date.IsZero() {
			s.Date = envelope.Date
		}
	}
	s.HasAttachment = hasAttachment(m.BodyStructure)
	return s
}

func hasAttachment(structure imap.BodyStructure) bool {
	found := false
	if structure != nil {
		structure.Walk(func(_ []int, part imap.BodyStructure) bool {
			if d := part.Disposition(); d != nil && strings.EqualFold(d.Value, "attachment") {
				found = true
			}
			return true
		})
	}
	return found
}

func addresses(list []imap.Address) []mail.Address {
	var out []mail.Address
	for _, a := range list {
		// Group markers have no address.
		if email := a.Addr(); email != "" {
			out = append(out, mail.Address{Name: term.Clean(a.Name, 0), Email: term.Clean(email, 0)})
		}
	}
	return out
}

var flagNames = []struct {
	flag mail.Flags
	name imap.Flag
}{
	{mail.Seen, imap.FlagSeen},
	{mail.Answered, imap.FlagAnswered},
	{mail.Flagged, imap.FlagFlagged},
	{mail.Deleted, imap.FlagDeleted},
	{mail.Draft, imap.FlagDraft},
}

// flagSet keeps the system flags and drops server keywords.
func flagSet(names []imap.Flag) mail.Flags {
	var flags mail.Flags
	for _, f := range flagNames {
		if slices.Contains(names, f.name) {
			flags |= f.flag
		}
	}
	return flags
}

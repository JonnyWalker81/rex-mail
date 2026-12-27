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
//
// It asks which messages are marked, of which there are few, and not which are
// left: in a folder of hundreds of thousands that answer is megabytes.
func (b *Backend) List(ctx context.Context, folder string, page mail.Page) ([]mail.Summary, int, error) {
	var summaries []mail.Summary
	var total int
	err := b.do(ctx, func(client *imapclient.Client) error {
		defer b.stage(ctx, "%s to list the messages", b.account.Host)()
		selecting := client.Select(folder, &imap.SelectOptions{ReadOnly: true})
		var finding *imapclient.FetchCommand
		if page.Through.UID != 0 {
			finding = client.Fetch(imap.UIDSetNum(imap.UID(page.Through.UID)), &imap.FetchOptions{UID: true})
		}
		// Until the FETCH below is answered the server may expunge nothing, so
		// the sequence numbers stay as this answer has them.
		searching := client.Search(&imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDeleted}}, nil)

		var found []*imapclient.FetchMessageBuffer
		var findErr error
		folderData, err := selected(folder, selecting)
		if finding != nil {
			found, findErr = finding.Collect()
		}
		marked, searchErr := searching.Wait()
		if err := cmp.Or(err, findErr, searchErr); err != nil {
			return err
		}

		deleted := marked.AllSeqNums()
		slices.Sort(deleted)
		count := client.Mailbox().NumMessages
		total = int(count) - len(deleted)
		limit := page.Limit
		if len(found) > 0 && folderData.UIDValidity == page.Through.UIDValidity {
			at, _ := slices.BinarySearch(deleted, found[0].SeqNum)
			depth := int(count-found[0].SeqNum) - (len(deleted) - at)
			if depth < mail.Reach {
				limit = max(limit, depth+1-page.Offset)
			}
		}
		summaries, err = summariesOf(client, folder, folderData.UIDValidity, newest(count, deleted, page.Offset, limit))
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return summaries, total, nil
}

// newest is limit sequence numbers counted down from count, without deleted,
// which is sorted, and the first offset of what is left.
func newest(count uint32, deleted []uint32, offset, limit int) imap.SeqSet {
	var out imap.SeqSet
	offset = max(offset, 0)
	for seq := count; seq > 0 && limit > 0; seq-- {
		if n := len(deleted); n > 0 && deleted[n-1] == seq {
			deleted = deleted[:n-1]
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		out.AddNum(seq)
		limit--
	}
	return out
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
	return summariesOf(client, folder, validity, imap.UIDSetNum(uids[start:end]...))
}

// summariesOf fetches the summaries of messages, newest first.
func summariesOf(client *imapclient.Client, folder string, validity uint32, which imap.NumSet) ([]mail.Summary, error) {
	if seqs, ok := which.(imap.SeqSet); ok && len(seqs) == 0 {
		return nil, nil
	}
	defer stopwatch.Start("fetch rows of %q", folder)()
	for tries := 1; ; tries++ {
		messages, err := client.Fetch(which, summaryItems()).Collect()
		if err != nil {
			return nil, err
		}
		var summaries []mail.Summary
		whole := true
		for _, m := range messages {
			// A change of flags that the server tells of by itself can be taken
			// for the answer, and has no UID.
			if m.UID == 0 {
				whole = false
				continue
			}
			id := mail.MessageID{Folder: folder, UIDValidity: validity, UID: uint32(m.UID)}
			summaries = append(summaries, summary(id, m))
		}
		if !whole && tries < 3 {
			continue
		}
		slices.SortFunc(summaries, func(a, b mail.Summary) int { return cmp.Compare(b.ID.UID, a.ID.UID) })
		return summaries, nil
	}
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

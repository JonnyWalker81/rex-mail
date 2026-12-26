package imap

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
)

// List returns a page of folder, newest arrival first, and the number of
// messages in the folder.
func (b *Backend) List(ctx context.Context, folder string, page mail.Page) ([]mail.Summary, int, error) {
	var summaries []mail.Summary
	var total int
	err := b.do(ctx, func(client *imapclient.Client) error {
		selected, err := selectFolder(client, folder, true)
		if err != nil {
			return err
		}
		found, err := client.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
		if err != nil {
			return err
		}
		uids := found.AllUIDs() // ascending, so the newest are at the end
		total = len(uids)
		end := max(total-max(page.Offset, 0), 0)
		start := max(end-max(page.Limit, 0), 0)
		summaries = nil
		if start == end {
			return nil
		}
		messages, err := client.Fetch(imap.UIDSetNum(uids[start:end]...), summaryItems()).Collect()
		if err != nil {
			return err
		}
		for _, m := range messages {
			id := mail.MessageID{Folder: folder, UIDValidity: selected.UIDValidity, UID: uint32(m.UID)}
			summaries = append(summaries, summary(id, m))
		}
		slices.SortFunc(summaries, func(a, b mail.Summary) int { return cmp.Compare(b.ID.UID, a.ID.UID) })
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return summaries, total, nil
}

func summaryItems() *imap.FetchOptions {
	return &imap.FetchOptions{
		UID:           true,
		Envelope:      true,
		Flags:         true,
		InternalDate:  true,
		RFC822Size:    true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
	}
}

func summary(id mail.MessageID, m *imapclient.FetchMessageBuffer) mail.Summary {
	s := mail.Summary{ID: id, Date: m.InternalDate, Flags: flagSet(m.Flags), Size: m.RFC822Size}
	if envelope := m.Envelope; envelope != nil {
		s.Subject = clean(envelope.Subject)
		s.From = addresses(envelope.From)
		s.To = addresses(envelope.To)
		if !envelope.Date.IsZero() {
			s.Date = envelope.Date
		}
	}
	if m.BodyStructure != nil {
		m.BodyStructure.Walk(func(_ []int, part imap.BodyStructure) bool {
			if d := part.Disposition(); d != nil && strings.EqualFold(d.Value, "attachment") {
				s.HasAttachment = true
			}
			return true
		})
	}
	return s
}

func addresses(list []imap.Address) []mail.Address {
	var out []mail.Address
	for _, a := range list {
		// Group markers have no address.
		if email := a.Addr(); email != "" {
			out = append(out, mail.Address{Name: clean(a.Name), Email: clean(email)})
		}
	}
	return out
}

// clean blanks control characters, so a header cannot drive the terminal that
// shows it.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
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

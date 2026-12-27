package imap

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
)

// capGmail is Gmail's extension, which brings the X-GM-RAW search key.
const capGmail imap.Cap = "X-GM-EXT-1"

// rawKey stands in for X-GM-RAW: the client writes it as a header search, which
// the wire then rewords. The value after it is quoted by the client.
const rawKey = "X-Rexmail-Gm-Raw"

// Search returns a page of the messages in folder that match query, newest
// arrival first, and the number that match.
//
// On Gmail, text and has:attachment are matched by Gmail's own search. Elsewhere
// has:attachment reads the structure of every message the rest of the query
// matches, which is slow in a large folder.
func (b *Backend) Search(ctx context.Context, folder string, query mail.Query, page mail.Page) ([]mail.Summary, int, error) {
	var summaries []mail.Summary
	var total int
	// Looking through a big folder can keep a server silent for long.
	err := b.on(ctx, b.main, 0, func(s *session) error {
		defer b.stage(ctx, "%s to search", b.account.Host)()
		selected, err := selectFolder(s.client, folder, true)
		if err != nil {
			return err
		}
		uids, err := s.search(query)
		if err != nil {
			return err
		}
		total = len(uids)
		if at, found := slices.BinarySearch(uids, imap.UID(page.Through.UID)); found && selected.UIDValidity == page.Through.UIDValidity && total-at <= mail.Reach {
			page.Limit = max(page.Limit, total-at-page.Offset)
		}
		summaries, err = pageOf(s.client, folder, selected.UIDValidity, uids, page)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return summaries, total, nil
}

// search returns the UIDs in the selected folder that match q, ascending.
func (s *session) search(q mail.Query) ([]imap.UID, error) {
	criteria := criteriaFor(q)
	gmail := s.wire != nil && s.client.Caps().Has(capGmail) && (len(q.Text) > 0 || q.HasAttachment)
	var edits []edit
	if gmail {
		// The header goes first among the headers, ahead of any user text that
		// could look like it.
		raw := imap.SearchCriteriaHeaderField{Key: rawKey, Value: gmailQuery(q)}
		criteria.Header = append([]imap.SearchCriteriaHeaderField{raw}, criteria.Header...)
		criteria.Text = nil
		edits = []edit{{`HEADER "` + rawKey + `" `, "X-GM-RAW "}}
	}

	found, err := s.uidSearch(criteria, edits)
	var reply *imap.Error
	if errors.As(err, &reply) && reply.Code == imap.ResponseCodeBadCharset && s.wire != nil {
		found, err = s.uidSearch(criteria, append(edits, edit{"CHARSET UTF-8 ", ""}))
	}
	if err != nil {
		return nil, err
	}
	uids := found.AllUIDs()
	if q.HasAttachment && !gmail {
		return withAttachments(s.client, uids)
	}
	return uids, nil
}

func (s *session) uidSearch(criteria *imap.SearchCriteria, edits []edit) (*imap.SearchData, error) {
	if len(edits) > 0 {
		defer s.wire.next(edits...)()
	}
	return s.client.UIDSearch(criteria, nil).Wait()
}

func criteriaFor(q mail.Query) *imap.SearchCriteria {
	c := notDeleted()
	c.Since, c.Before, c.Text = q.Since, q.Before, q.Text
	for _, h := range []imap.SearchCriteriaHeaderField{{Key: "From", Value: q.From}, {Key: "To", Value: q.To}, {Key: "Subject", Value: q.Subject}} {
		if h.Value != "" {
			c.Header = append(c.Header, h)
		}
	}
	if q.Unread {
		c.NotFlag = append(c.NotFlag, imap.FlagSeen)
	}
	if q.Flagged {
		c.Flag = []imap.Flag{imap.FlagFlagged}
	}
	return c
}

// gmailQuery words the text of q in Gmail's search syntax. A single word is
// left as typed, so OR and -word work; a phrase, or a word with a colon, is
// quoted so that it stays text.
func gmailQuery(q mail.Query) string {
	var terms []string
	for _, t := range q.Text {
		if strings.ContainsFunc(t, func(r rune) bool { return unicode.IsSpace(r) || r == ':' }) {
			// Gmail has no escape for a quote inside quotes.
			t = `"` + strings.ReplaceAll(t, `"`, " ") + `"`
		}
		terms = append(terms, t)
	}
	if q.HasAttachment {
		terms = append(terms, "has:attachment")
	}
	return strings.Join(terms, " ")
}

// withAttachments keeps the messages that have one.
func withAttachments(client *imapclient.Client, uids []imap.UID) ([]imap.UID, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	messages, err := fetchWhole(client, imap.UIDSetNum(uids...), &imap.FetchOptions{
		UID:           true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
	}, func(m *imapclient.FetchMessageBuffer) bool { return m.BodyStructure != nil })
	if err != nil {
		return nil, err
	}
	var keep []imap.UID
	for _, m := range messages {
		if hasAttachment(m.BodyStructure) {
			keep = append(keep, m.UID)
		}
	}
	slices.Sort(keep)
	return keep, nil
}

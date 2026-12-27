package compose

import (
	"bytes"
	"context"
	"strings"

	"github.com/emersion/go-message"

	"rex-mail/internal/mail"
)

// ParseSaved reads a message of a drafts folder back as the draft it is, to go
// on with. Its attachments stay in that message, which the draft names as its
// original. incomplete says that it names a recipient who cannot be written to,
// and who is left out.
func ParseSaved(ctx context.Context, id mail.MessageID, raw []byte) (d Draft, incomplete bool, err error) {
	o, err := ParseOriginal(ctx, id, raw)
	if err != nil {
		return Draft{}, false, err
	}
	var header message.Header
	if entity, _ := message.Read(bytes.NewReader(raw)); entity != nil {
		header = entity.Header
	}
	d = Draft{To: o.To, Cc: o.Cc, Bcc: addresses(header, "Bcc"), Subject: o.Subject, References: ids(header, "References")}
	if len(o.From) > 0 {
		d.From = o.From[0]
	}
	if found := ids(header, "In-Reply-To"); len(found) > 0 {
		d.InReplyTo = found[0]
	}
	if d.Body = o.Text; d.Body != "" {
		d.Body = strings.TrimRight(d.Body, "\n") + "\n"
	}
	// The view drops the space that makes a line the signature mark.
	d.Body = strings.ReplaceAll(d.Body, "\n--\n", "\n-- \n")
	for i, name := range o.Attachments {
		d.Original, d.OriginalMessageID = &id, o.MessageID
		d.Attachments = append(d.Attachments, Attachment{Part: i + 1, Name: name})
	}
	incomplete = lost(header, "To", d.To) || lost(header, "Cc", d.Cc) || lost(header, "Bcc", d.Bcc)
	return d, incomplete, nil
}

package compose

import (
	"slices"
	"strings"

	"rex-mail/internal/mail"
)

// New is an empty draft.
func New(from mail.Address) Draft { return Draft{From: from} }

// Reply answers the sender of o, at its Reply-To if it has one. own is the
// account's addresses, each with all its plus-addresses: a reply to a message of
// one's own goes where that message went.
func Reply(o Original, from mail.Address, own []string) Draft {
	d := answer(o, from)
	d.To = others(replyTarget(o), own, map[string]bool{})
	// Only a message that is all one's own goes on to where it went. A sender
	// who cannot be written to leaves To empty.
	if len(d.To) == 0 && len(replyTarget(o)) > 0 && !o.UnusableSender {
		d.To = others(o.To, own, map[string]bool{})
	}
	return d
}

// ReplyAll is Reply that also goes to everyone the message went to, never to
// one of own.
func ReplyAll(o Original, from mail.Address, own []string) Draft {
	d := answer(o, from)
	seen := map[string]bool{}
	d.To = others(slices.Concat(replyTarget(o), o.To), own, seen)
	d.Cc = others(o.Cc, own, seen)
	return d
}

func replyTarget(o Original) []mail.Address {
	if len(o.ReplyTo) > 0 {
		return o.ReplyTo
	}
	return o.From
}

// others is list without own, without what is in seen, and without repeats.
func others(list []mail.Address, own []string, seen map[string]bool) []mail.Address {
	var out []mail.Address
	for _, a := range list {
		key := strings.ToLower(a.Email)
		if seen[key] || isOwn(own, a.Email) {
			continue
		}
		seen[key] = true
		out = append(out, a)
	}
	return out
}

// isOwn reports whether email is one of own, or a plus-address of one:
// me+lists@example.org reaches me@example.org.
func isOwn(own []string, email string) bool {
	local, domain, _ := strings.Cut(email, "@")
	base, _, _ := strings.Cut(local, "+")
	return slices.ContainsFunc(own, func(mine string) bool {
		return strings.EqualFold(mine, email) || strings.EqualFold(mine, base+"@"+domain)
	})
}

// answer is what every reply to o holds.
func answer(o Original, from mail.Address) Draft {
	d := Draft{From: from, Subject: prefixed("Re", o.Subject, "re:"), Original: &o.ID, OriginalMessageID: o.MessageID, InReplyTo: o.MessageID}
	d.References = slices.Clone(o.References)
	if o.MessageID != "" {
		d.References = append(d.References, o.MessageID)
	}
	if n := len(d.References); n > maxReferences {
		d.References = slices.Delete(d.References, 1, n-maxReferences+1)
	}
	d.Body = "\n\n" + Quote(o)
	return d
}

// prefixed is subject with prefix, unless it already starts with one of have.
func prefixed(prefix, subject string, have ...string) string {
	for _, h := range have {
		if len(subject) >= len(h) && strings.EqualFold(subject[:len(h)], h) {
			return subject
		}
	}
	return strings.TrimRight(prefix+": "+subject, " ")
}

// Quote is o's text behind quote marks, under a line saying who wrote it.
func Quote(o Original) string {
	who := "someone"
	if len(o.From) > 0 {
		who = mail.FormatAddress(o.From[0])
	}
	attribution := who + " wrote:"
	if !o.Date.IsZero() {
		attribution = "On " + o.Date.Format("Mon, 2 Jan 2006 at 15:04 -0700") + ", " + attribution
	}
	var b strings.Builder
	b.WriteString(attribution + "\n")
	for line := range strings.SplitSeq(o.Text, "\n") {
		switch {
		case strings.HasPrefix(line, ">"):
			b.WriteString(">" + line + "\n")
		default:
			b.WriteString(quoted(1, line) + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// Forward passes o on, text and attachments, to recipients still to be named.
func Forward(o Original, from mail.Address) Draft {
	d := Draft{From: from, Subject: prefixed("Fwd", o.Subject, "fwd:", "fw:"), Original: &o.ID, OriginalMessageID: o.MessageID}
	var b strings.Builder
	b.WriteString("\n\n---------- Forwarded message ----------\n")
	header := func(name, value string) {
		if value != "" {
			b.WriteString(name + ": " + value + "\n")
		}
	}
	header("From", formatList(o.From))
	if !o.Date.IsZero() {
		header("Date", o.Date.Format("Mon, 2 Jan 2006 15:04 -0700"))
	}
	header("Subject", o.Subject)
	header("To", formatList(o.To))
	header("Cc", formatList(o.Cc))
	b.WriteString("\n" + o.Text)
	d.Body = b.String()
	for i, name := range o.Attachments {
		d.Attachments = append(d.Attachments, Attachment{Part: i + 1, Name: name})
	}
	return d
}

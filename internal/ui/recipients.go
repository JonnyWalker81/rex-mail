package ui

import (
	"fmt"
	"slices"
	"strings"

	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

// Whom a message goes to is what a hostile message would have the user miss: a
// Reply-To can name more people than one, behind a name as long as it likes. So
// the review pane gives each address whole, on lines of its own, and a draft is
// sent only once all of them have been on screen. Where there is no room for
// that, the number of recipients is said, and comes first.

// recipients is the addresses that the draft goes to.
func (o Outgoing) recipients() []string {
	var out []string
	for _, a := range slices.Concat(o.To, o.Cc, o.Bcc) {
		out = append(out, a.Email)
	}
	return out
}

// NameRecipients says in at most width cells how many recipients there are, and
// which is the first if there is room for that. One alone needs no number.
func NameRecipients(emails []string, width int) string {
	const least = 12 // of an address, to be of use
	switch len(emails) {
	case 0:
		return "nobody"
	case 1:
		return ShortAddress(emails[0], width)
	}
	count := fmt.Sprintf("%d recipients", len(emails))
	if room := width - len(count) - len(", first "); room >= least {
		return count + ", first " + ShortAddress(emails[0], room)
	}
	return count
}

// ShortAddress is an address in at most width cells. What is cut is its start,
// never the end of the domain, which says where the mail goes.
func ShortAddress(email string, width int) string {
	// Only ASCII addresses are written to.
	if len(email) <= width {
		return email
	}
	local, domain, _ := strings.Cut(email, "@")
	if room := width - len(domain) - len("@"); room > 1 {
		return local[:room-1] + "…@" + domain
	}
	return "…" + email[len(email)-max(width-1, 0):]
}

// reviewLine is a line of the review pane.
type reviewLine struct {
	spans []term.Span
	// recipient is the number, from 1, of the one that the line is about, or 0.
	recipient int
	// attachment is likewise that of an attachment.
	attachment int
}

// width is the cells that the whole line takes. In a pane narrower than that,
// its end is cut off.
func (l reviewLine) width() int {
	total := 0
	for _, span := range l.spans {
		total += term.Width(span.Text)
	}
	return total
}

const labelWidth = 9

// addressLines gives each address of list whole, under a label that counts them.
// The first of them is recipient number from.
func addressLines(label string, list []mail.Address, from, width int) []reviewLine {
	var out []reviewLine
	label = fmt.Sprintf("%-*s", labelWidth, fmt.Sprintf("%s (%d)", label, len(list)))
	for i, a := range list {
		for _, row := range addressRows(a, width-len(label)) {
			out = append(out, reviewLine{spans: append([]term.Span{{Text: label}}, row...), recipient: from + i})
			label = strings.Repeat(" ", len(label))
		}
	}
	return out
}

// addressRows is an address in rows of at most width cells, and then as much of
// the name as there is room for. A row that goes on with an address is set in, so
// that it does not look like another one.
func addressRows(a mail.Address, width int) [][]term.Span {
	const setIn = "  "
	first, rest := term.Cut(a.Email, max(width, 1))
	rows := [][]term.Span{{{Text: first, Style: bold}}}
	used := term.Width(first)
	if rest != "" {
		for _, row := range term.Rows(rest, max(width-len(setIn), 1)) {
			rows = append(rows, []term.Span{{Text: setIn}, {Text: row, Style: bold}})
			used = len(setIn) + term.Width(row)
		}
	}
	if room := width - used - 2; a.Name != "" && room > 0 {
		last := len(rows) - 1
		rows[last] = append(rows[last], term.Span{Text: "  " + term.Truncate(a.Name, room), Style: dim})
	}
	return rows
}

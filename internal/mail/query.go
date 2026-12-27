package mail

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Query selects messages. A message matches when it satisfies every field that
// is set, so the zero Query matches all of them.
type Query struct {
	// Text is words and phrases to find anywhere in the message.
	Text              []string
	From, To, Subject string
	Since, Before     time.Time // days, by arrival; Since includes its day and Before does not
	Unread, Flagged   bool
	HasAttachment     bool
}

// ParseQuery reads a line typed by a user, such as
//
//	from:ada subject:"build failed" is:unread invoice
//
// The operators are from:, to:, subject:, since:YYYY-MM-DD, before:YYYY-MM-DD,
// is:unread, is:flagged (or is:starred) and has:attachment. Anything else is
// text to find. Double quotes keep spaces and colons in one piece, and inside
// them \" and \\ stand for the character.
func ParseQuery(line string) (Query, error) {
	words, err := splitQuery(line)
	if err != nil {
		return Query{}, err
	}
	var q Query
	for _, w := range words {
		if w.operator == "" {
			if w.value != "" {
				q.Text = append(q.Text, w.value)
			}
			continue
		}
		if err := q.apply(w.operator, w.value); err != nil {
			return Query{}, err
		}
	}
	return q, nil
}

func (q *Query) apply(operator, value string) error {
	if value == "" {
		return fmt.Errorf("%s: needs a value", operator)
	}
	text := func(field *string) error {
		if *field != "" {
			return fmt.Errorf("%s: is given twice", operator)
		}
		*field = value
		return nil
	}
	day := func(field *time.Time) error {
		if !field.IsZero() {
			return fmt.Errorf("%s: is given twice", operator)
		}
		t, err := time.Parse(time.DateOnly, value)
		if err != nil {
			return fmt.Errorf("%s:%s is not a date like 2026-01-31", operator, value)
		}
		*field = t
		return nil
	}
	switch operator {
	case "from":
		return text(&q.From)
	case "to":
		return text(&q.To)
	case "subject":
		return text(&q.Subject)
	case "since":
		return day(&q.Since)
	case "before":
		return day(&q.Before)
	case "is":
		switch strings.ToLower(value) {
		case "unread":
			q.Unread = true
		case "flagged", "starred":
			q.Flagged = true
		default:
			return fmt.Errorf("is:%s is unknown; use is:unread or is:flagged", value)
		}
	case "has":
		if !strings.EqualFold(value, "attachment") {
			return fmt.Errorf("has:%s is unknown; use has:attachment", value)
		}
		q.HasAttachment = true
	default:
		return fmt.Errorf("unknown operator %s: (put it in quotes to search for it)", operator)
	}
	return nil
}

type queryWord struct {
	operator string // lower case; "" for text
	value    string
}

func splitQuery(line string) ([]queryWord, error) {
	var words []queryWord
	var word queryWord
	var value strings.Builder
	quoted, escaped, started, literal := false, false, false, false
	end := func() {
		if started {
			word.value = value.String()
			words = append(words, word)
		}
		word, started, literal = queryWord{}, false, false
		value.Reset()
	}
	for _, r := range line {
		switch {
		case escaped:
			if r != '"' && r != '\\' {
				value.WriteByte('\\')
			}
			value.WriteRune(r)
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted, started, literal = !quoted, true, true
		case !quoted && unicode.IsSpace(r):
			end()
		case r == ':' && !literal && word.operator == "" && isOperator(value.String()):
			word.operator = strings.ToLower(value.String())
			value.Reset()
		default:
			started = true
			value.WriteRune(r)
		}
	}
	if quoted {
		return nil, errors.New("a quote is not closed")
	}
	end()
	return words, nil
}

// isOperator reports whether s, found before a colon, names an operator. A time
// such as 12:30 does not.
func isOperator(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z')
	}) < 0
}

package mail_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/mail"
)

func TestParseQuery(t *testing.T) {
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }
	for line, want := range map[string]mail.Query{
		"":    {},
		`   `: {},
		`from:ada subject:"build failed" is:unread invoice`: {From: "ada", Subject: "build failed", Unread: true, Text: []string{"invoice"}},
		`TO:bob@example.org Is:Starred HAS:Attachment`:      {To: "bob@example.org", Flagged: true, HasAttachment: true},
		`since:2026-01-31 before:2026-03-01 is:flagged`:     {Since: day(1, 31), Before: day(3, 1), Flagged: true},
		`"exact phrase" word ""`:                            {Text: []string{"exact phrase", "word"}},
		`"from:ada" 12:30 :) café`:                          {Text: []string{"from:ada", "12:30", ":)", "café"}},
		`subject:"say \"hi\" \\ \n"`:                        {Subject: `say "hi" \ \n`},
		`subject:re:plan from:"Ada Lovelace"`:               {Subject: "re:plan", From: "Ada Lovelace"},
	} {
		got, err := mail.ParseQuery(line)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("ParseQuery(%q) = %+v, %v; want %+v", line, got, err, want)
		}
	}
}

func TestParseQueryErrors(t *testing.T) {
	for line, mention := range map[string]string{
		`label:work`:                        "label:",
		`http://example.org`:                "http:",
		`from:`:                             "from:",
		`subject:""`:                        "subject:",
		`from:ada from:bob`:                 "twice",
		`since:2026-1-1`:                    "2026-1-1",
		`before:2026-02-30`:                 "2026-02-30",
		`since:2026-01-01 since:2026-02-02`: "twice",
		`is:read`:                           "is:read",
		`has:link`:                          "has:link",
		`subject:"open`:                     "quote",
	} {
		q, err := mail.ParseQuery(line)
		if err == nil || !strings.Contains(err.Error(), mention) {
			t.Errorf("ParseQuery(%q) = %+v, %v; want an error naming %q", line, q, err, mention)
		}
	}
}

package imap_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
)

// seedSearch delivers messages that each differ from the others in one way.
func seedSearch(t *testing.T, s *server) {
	t.Helper()
	put := func(day int, headers, body string, flags ...goimap.Flag) {
		raw := strings.ReplaceAll(headers+"\n\n"+body+"\n", "\n", "\r\n")
		_, err := s.user.Append("INBOX", strings.NewReader(raw), &goimap.AppendOptions{
			Flags: flags,
			Time:  time.Date(2026, 3, day, 12, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	put(1, "From: Ada <ada@example.org>\nTo: me@example.org\nSubject: build failed", "see the invoice", goimap.FlagSeen)
	put(2, "From: Bob <bob@example.org>\nTo: team@example.org\nSubject: lunch", "at noon?")
	put(3, "From: Ada <ada@example.org>\nTo: me@example.org\nSubject: holiday", "photos", goimap.FlagSeen, goimap.FlagFlagged)
	put(4, "From: Cleo <cleo@example.org>\nTo: me@example.org\nSubject: =?utf-8?q?Caf=C3=A9_menu?=", "crème brûlée")
	put(5, "From: Bob <bob@example.org>\nTo: me@example.org\nSubject: report\nContent-Type: multipart/mixed; boundary=x",
		"--x\nContent-Type: text/plain\n\nattached\n--x\nContent-Type: application/pdf\nContent-Disposition: attachment; filename=a.pdf\n\n%PDF\n--x--")
}

func TestSearch(t *testing.T) {
	s := startServer(t, serverConfig{})
	seedSearch(t, s)
	b := connect(t, s)
	for line, want := range map[string][]string{
		"":                                   {"report", "Café menu", "holiday", "lunch", "build failed"},
		"from:ada":                           {"holiday", "build failed"},
		"to:team":                            {"lunch"},
		`subject:"build failed"`:             {"build failed"},
		"invoice":                            {"build failed"},
		"from:ada invoice":                   {"build failed"},
		"from:bob invoice":                   nil,
		"since:2026-03-04":                   {"report", "Café menu"},
		"before:2026-03-02":                  {"build failed"},
		"since:2026-03-02 before:2026-03-03": {"lunch"},
		"is:unread":                          {"report", "Café menu", "lunch"},
		"is:flagged":                         {"holiday"},
		"has:attachment":                     {"report"},
		"from:bob has:attachment":            {"report"},
		"from:ada has:attachment":            nil,
		"subject:café":                       {"Café menu"},
		"brûlée is:unread":                   {"Café menu"},
		`from:"ada\" SEEN"`:                  nil,
	} {
		query, err := mail.ParseQuery(line)
		if err != nil {
			t.Fatal(err)
		}
		got, total, err := b.Search(testContext(t), "INBOX", query, mail.Page{Limit: 10})
		if err != nil || total != len(want) || !slices.Equal(subjects(got), want) {
			t.Errorf("%q: %v of %d, %v; want %v", line, subjects(got), total, err, want)
		}
	}
	if strings.Contains(s.received(), "X-GM") {
		t.Error("sent Gmail syntax to a server that is not Gmail")
	}
}

func TestSearchPages(t *testing.T) {
	s := startServer(t, serverConfig{})
	seedSearch(t, s)
	b := connect(t, s)
	query := mail.Query{To: "me@example.org"}
	for _, tt := range []struct {
		page mail.Page
		want []string
	}{
		{mail.Page{Limit: 3}, []string{"report", "Café menu", "holiday"}},
		{mail.Page{Offset: 3, Limit: 3}, []string{"build failed"}},
		{mail.Page{Offset: 4, Limit: 3}, nil},
	} {
		got, total, err := b.Search(testContext(t), "INBOX", query, tt.page)
		if err != nil || total != 4 || !slices.Equal(subjects(got), tt.want) {
			t.Errorf("%+v: %v of %d, %v", tt.page, subjects(got), total, err)
		}
		for _, m := range got {
			if _, err := b.Fetch(testContext(t), m.ID); err != nil {
				t.Errorf("fetch of a result: %v", err)
			}
		}
	}
}

func TestSearchNoFolder(t *testing.T) {
	s := startServer(t, serverConfig{})
	_, _, err := connect(t, s).Search(testContext(t), "Gone", mail.Query{}, mail.Page{Limit: 1})
	if !errors.Is(err, mail.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// gmail makes the in-memory server pass for Gmail, answering X-GM-RAW as if it
// were TEXT.
func gmail(c serverConfig) serverConfig {
	c.said = func(s string) string { return strings.Replace(s, "IMAP4rev1", "IMAP4rev1 X-GM-EXT-1", 1) }
	c.heard = func(s string) string { return strings.Replace(s, "X-GM-RAW ", "TEXT ", 1) }
	return c
}

func TestSearchOnGmail(t *testing.T) {
	serverTLS, clientTLS := selfSigned(t)
	for name, tt := range map[string]struct {
		config   serverConfig
		security string
	}{
		"plain": {serverConfig{}, `imap.security = "insecure"`},
		"tls":   {serverConfig{tls: serverTLS}, `imap.security = "tls"`},
	} {
		t.Run(name, func(t *testing.T) {
			s := startServer(t, gmail(tt.config))
			seedSearch(t, s)
			b := imap.New(account(t, s.addr, tt.security), clientTLS)
			defer b.Close()
			search := func(query mail.Query) []string {
				t.Helper()
				got, _, err := b.Search(testContext(t), "INBOX", query, mail.Page{Limit: 10})
				if err != nil {
					t.Fatal(err)
				}
				return subjects(got)
			}
			sent := func(command string) {
				t.Helper()
				if !strings.Contains(s.received(), command+"\r\n") {
					t.Errorf("no %q in:\n%s", command, s.received())
				}
			}

			if got := search(mail.Query{Text: []string{"invoice"}, From: "ada"}); !slices.Equal(got, []string{"build failed"}) {
				t.Errorf("got %v", got)
			}
			sent(`UID SEARCH X-GM-RAW "invoice" FROM "ada" UNDELETED`)

			search(mail.Query{Text: []string{"two words", "from:x", "-no"}, HasAttachment: true})
			sent(`UID SEARCH X-GM-RAW "\"two words\" \"from:x\" -no has:attachment" UNDELETED`)

			// A value that imitates the stand-in stays a value.
			search(mail.Query{Text: []string{"a"}, Subject: `HEADER "X-Rexmail-Gm-Raw" `})
			sent(`UID SEARCH X-GM-RAW "a" SUBJECT "HEADER \"X-Rexmail-Gm-Raw\" " UNDELETED`)

			search(mail.Query{From: "ada"})
			sent(`UID SEARCH FROM "ada" UNDELETED`)
		})
	}
}

// charsetless refuses a search that names a charset, as some servers do.
type charsetless struct {
	imapserver.SessionIMAP4rev2
	server **server
}

func (c charsetless) Search(kind imapserver.NumKind, criteria *goimap.SearchCriteria, options *goimap.SearchOptions) (*goimap.SearchData, error) {
	heard := (*c.server).received()
	if strings.Contains(heard[strings.LastIndex(heard, "UID SEARCH"):], "CHARSET") {
		return nil, &goimap.Error{Type: goimap.StatusResponseTypeNo, Code: goimap.ResponseCodeBadCharset, Text: "no CHARSET"}
	}
	return c.SessionIMAP4rev2.Search(kind, criteria, options)
}

func TestSearchWithoutCharsetWhenRefused(t *testing.T) {
	var s *server
	wrap := func(inner imapserver.SessionIMAP4rev2) imapserver.Session { return charsetless{inner, &s} }
	for name, config := range map[string]serverConfig{
		"imap":  {wrap: wrap},
		"gmail": gmail(serverConfig{wrap: wrap}),
	} {
		t.Run(name, func(t *testing.T) {
			s = startServer(t, config)
			seedSearch(t, s)
			got, _, err := connect(t, s).Search(testContext(t), "INBOX", mail.Query{Text: []string{"brûlée"}}, mail.Page{Limit: 10})
			if err != nil || !slices.Equal(subjects(got), []string{"Café menu"}) {
				t.Errorf("got %v, %v", subjects(got), err)
			}
			if !strings.Contains(s.received(), "CHARSET UTF-8") {
				t.Error("never tried CHARSET UTF-8")
			}
		})
	}
}

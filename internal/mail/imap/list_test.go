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
)

func subjects(summaries []mail.Summary) []string {
	var out []string
	for _, s := range summaries {
		out = append(out, s.Subject)
	}
	return out
}

func TestFoldersWithCounts(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.create(t, "Projects/rex")
	s.deliver(t, "INBOX", letter("a"))
	s.deliver(t, "INBOX", letter("b"), goimap.FlagSeen)
	s.deliver(t, "INBOX", letter("c"))

	got, err := connect(t, s).Folders(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []mail.Folder{
		{Name: "INBOX", Delimiter: '/', Role: mail.RoleInbox, Unread: 2, Total: 3},
		{Name: "Projects/rex", Delimiter: '/', Role: mail.RoleNone},
	}
	if !slices.Equal(got, want) {
		t.Errorf("folders = %+v, want %+v", got, want)
	}
}

func TestFoldersFilter(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.create(t, "Sent")
	s.create(t, "Noise")

	got, err := connect(t, s, `folders = ["Sent", "INBOX", "Gone"]`).Folders(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range got {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"INBOX", "Sent"}) {
		t.Errorf("folders = %v", names)
	}
}

// listing answers LIST with a fixed set of folders and attributes, which the
// in-memory server cannot be told to hold.
type listing struct {
	imapserver.SessionIMAP4rev2
	boxes []goimap.ListData
}

func (l listing) List(w *imapserver.ListWriter, _ string, _ []string, _ *goimap.ListOptions) error {
	for _, box := range l.boxes {
		if err := w.WriteList(&box); err != nil {
			return err
		}
	}
	return nil
}

func TestFolderRoles(t *testing.T) {
	boxes := []struct {
		name string
		attr goimap.MailboxAttr
		want mail.Role
	}{
		{"INBOX", "", mail.RoleInbox},
		{"Outgoing", goimap.MailboxAttrSent, mail.RoleSent},
		{"Unfinished", goimap.MailboxAttrDrafts, mail.RoleDrafts},
		{"Rubbish", goimap.MailboxAttrTrash, mail.RoleTrash},
		{"Bulk", goimap.MailboxAttrJunk, mail.RoleJunk},
		{"Old", goimap.MailboxAttrArchive, mail.RoleArchive},
		{"Everything", goimap.MailboxAttrAll, mail.RoleAll},
		{"Stars", goimap.MailboxAttrFlagged, mail.RoleFlagged},
		{"[Gmail]/All Mail", "", mail.RoleAll},
		{"[Gmail]/Bin", "", mail.RoleTrash},
		{"[Gmail]/Drafts", "", mail.RoleDrafts},
		{"[Gmail]/Important", "", mail.RoleNone},
		{"[Gmail]/Sent Mail", "", mail.RoleSent},
		{"[Gmail]/Spam", "", mail.RoleJunk},
		{"[Gmail]/Starred", "", mail.RoleFlagged},
		{"[Google Mail]/Trash", "", mail.RoleTrash},
		{"Sent", "", mail.RoleNone},
	}
	parent := goimap.ListData{Mailbox: "[Gmail]", Delim: '/', Attrs: []goimap.MailboxAttr{goimap.MailboxAttrNoSelect}}
	answer := []goimap.ListData{parent}
	for _, box := range boxes {
		data := goimap.ListData{Mailbox: box.name, Delim: '/'}
		if box.attr != "" {
			data.Attrs = []goimap.MailboxAttr{box.attr}
		}
		answer = append(answer, data)
	}
	s := startServer(t, serverConfig{wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
		return listing{inner, answer}
	}})
	for _, box := range boxes[1:] {
		s.create(t, box.name)
	}

	got, err := connect(t, s).Folders(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(boxes) {
		t.Fatalf("got %d folders, want %d without the unselectable one: %+v", len(got), len(boxes), got)
	}
	for i, box := range boxes {
		if got[i].Name != box.name || got[i].Role != box.want {
			t.Errorf("folder %d = %q %v, want %q %v", i, got[i].Name, got[i].Role, box.name, box.want)
		}
	}
}

func TestListNewestFirstWithDecodedHeaders(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.deliver(t, "INBOX", letter("first"), goimap.FlagSeen, goimap.FlagFlagged)
	s.deliver(t, "INBOX", "From: =?utf-8?b?SsO8cmdlbiBNw7xsbGVy?= <jm@example.org>\n"+
		"To: me@example.org, Bob <bob@example.org>\n"+
		"Subject: =?utf-8?q?Gr=C3=BC=C3=9Fe_aus_K=C3=B6ln?=\n"+
		"Date: Tue, 03 Mar 2026 10:00:00 +0100\n\nHallo.\n")
	s.deliver(t, "INBOX", "From: ann@example.org\nSubject: =?utf-8?q?bell=07_and_=1B[2J?=\n\nno date header\n")

	got, total, err := connect(t, s).List(testContext(t), "INBOX", mail.Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"bell  and  [2J", "Grüße aus Köln", "first"}; total != 3 || !slices.Equal(subjects(got), want) {
		t.Fatalf("total %d, subjects %q, want %q", total, subjects(got), want)
	}
	köln := got[1]
	if want := []mail.Address{{Name: "Jürgen Müller", Email: "jm@example.org"}}; !slices.Equal(köln.From, want) {
		t.Errorf("from = %+v", köln.From)
	}
	if want := []mail.Address{{Email: "me@example.org"}, {Name: "Bob", Email: "bob@example.org"}}; !slices.Equal(köln.To, want) {
		t.Errorf("to = %+v", köln.To)
	}
	if want := time.Date(2026, 3, 3, 9, 0, 0, 0, time.UTC); !köln.Date.Equal(want) {
		t.Errorf("date = %v, want the Date header %v", köln.Date, want)
	}
	if want := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC); !got[0].Date.Equal(want) {
		t.Errorf("date = %v, want the arrival time %v", got[0].Date, want)
	}
	if got[2].Flags != mail.Seen|mail.Flagged || köln.Flags != 0 {
		t.Errorf("flags = %b and %b", got[2].Flags, köln.Flags)
	}
	if köln.Size < 100 || köln.HasAttachment {
		t.Errorf("size %d, attachment %v", köln.Size, köln.HasAttachment)
	}
}

// rawSubject sends one message's subject still encoded, as servers do. The
// in-memory server would decode it first.
type rawSubject struct {
	imapserver.SessionIMAP4rev2
	subject string
}

func (r rawSubject) Fetch(w *imapserver.FetchWriter, _ goimap.NumSet, _ *goimap.FetchOptions) error {
	message := w.CreateMessage(1)
	message.WriteUID(1)
	message.WriteEnvelope(&goimap.Envelope{Subject: r.subject})
	message.WriteBodyStructure(imapserver.ExtractBodyStructure(strings.NewReader("\r\nbody")))
	return message.Close()
}

func TestListDecodesLegacyCharsets(t *testing.T) {
	s := startServer(t, serverConfig{wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
		return rawSubject{inner, "=?windows-1252?q?=93smart=94_=80?="}
	}})
	s.deliver(t, "INBOX", letter("replaced"))

	got, _, err := connect(t, s).List(testContext(t), "INBOX", mail.Page{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"“smart” €"}; !slices.Equal(subjects(got), want) {
		t.Errorf("subjects = %q, want %q", subjects(got), want)
	}
}

func TestListPages(t *testing.T) {
	s := startServer(t, serverConfig{})
	for _, subject := range []string{"1", "2", "3", "4", "5"} {
		s.deliver(t, "INBOX", letter(subject))
	}
	b := connect(t, s)
	for _, tt := range []struct {
		page mail.Page
		want []string
	}{
		{mail.Page{Offset: 0, Limit: 2}, []string{"5", "4"}},
		{mail.Page{Offset: 2, Limit: 2}, []string{"3", "2"}},
		{mail.Page{Offset: 4, Limit: 2}, []string{"1"}},
		{mail.Page{Offset: 5, Limit: 2}, nil},
		{mail.Page{Offset: 50, Limit: 2}, nil},
		{mail.Page{Offset: 0, Limit: 0}, nil},
		{mail.Page{Offset: 0, Limit: 50}, []string{"5", "4", "3", "2", "1"}},
	} {
		got, total, err := b.List(testContext(t), "INBOX", tt.page)
		if err != nil {
			t.Fatalf("%+v: %v", tt.page, err)
		}
		if total != 5 || !slices.Equal(subjects(got), tt.want) {
			t.Errorf("%+v: total %d, subjects %q, want %q", tt.page, total, subjects(got), tt.want)
		}
	}
}

func TestListEmptyFolder(t *testing.T) {
	s := startServer(t, serverConfig{})
	got, total, err := connect(t, s).List(testContext(t), "INBOX", mail.Page{Limit: 10})
	if err != nil || total != 0 || len(got) != 0 {
		t.Errorf("got %v, total %d, err %v", got, total, err)
	}
}

func TestListMissingFolder(t *testing.T) {
	s := startServer(t, serverConfig{})
	b := connect(t, s)
	_, _, err := b.List(testContext(t), "Nope", mail.Page{Limit: 10})
	if !errors.Is(err, mail.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if _, err := b.Folders(testContext(t)); err != nil {
		t.Errorf("after a refused request: %v", err)
	}
}

func TestListReportsAttachments(t *testing.T) {
	s := startServer(t, serverConfig{})
	multipart := func(disposition string) string {
		return "Subject: x\nContent-Type: multipart/mixed; boundary=b\n\n" +
			"--b\nContent-Type: text/plain\n\nsee file\n" +
			"--b\nContent-Type: application/pdf\nContent-Disposition: " + disposition + "\n\n%PDF\n--b--\n"
	}
	s.deliver(t, "INBOX", multipart("inline"))
	s.deliver(t, "INBOX", multipart(`attachment; filename="a.pdf"`))

	got, _, err := connect(t, s).List(testContext(t), "INBOX", mail.Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !got[0].HasAttachment || got[1].HasAttachment {
		t.Errorf("attachment = %v, inline = %v", got[0].HasAttachment, got[1].HasAttachment)
	}
}

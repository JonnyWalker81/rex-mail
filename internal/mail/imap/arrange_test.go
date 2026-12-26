package imap_test

import (
	"slices"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"rex-mail/internal/mail"
)

func listed(t *testing.T, s *server, extra ...string) []mail.Folder {
	t.Helper()
	got, err := connect(t, s, extra...).Folders(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		got[i].Delimiter = 0
	}
	return got
}

func TestFolderOrderHideAndAliases(t *testing.T) {
	s := startServer(t, serverConfig{})
	for _, name := range []string{"Alpha", "Noise", "Sent Items", "Zulu"} {
		s.create(t, name)
	}

	got := listed(t, s,
		`folders.order = ["Zulu", "Sent", "Gone", "INBOX"]`,
		`folders.hide = ["Noise"]`,
		`folders.aliases = { Sent = "Sent Items" }`)
	want := []mail.Folder{
		{Name: "Zulu"},
		{Name: "Sent Items", Alias: "Sent"},
		{Name: "INBOX", Role: mail.RoleInbox},
		{Name: "Alpha"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("folders = %+v, want %+v", got, want)
	}
}

func TestFoldersOnly(t *testing.T) {
	s := startServer(t, serverConfig{})
	s.create(t, "Sent")
	s.create(t, "Noise")

	got := listed(t, s, `folders.only = ["Sent", "INBOX", "Gone"]`)
	want := []mail.Folder{{Name: "INBOX", Role: mail.RoleInbox}, {Name: "Sent"}}
	if !slices.Equal(got, want) {
		t.Errorf("folders = %+v", got)
	}
}

func TestFolderRoleOverrides(t *testing.T) {
	boxes := []goimap.ListData{
		{Mailbox: "Everything", Attrs: []goimap.MailboxAttr{goimap.MailboxAttrAll}},
		{Mailbox: "Old", Attrs: []goimap.MailboxAttr{goimap.MailboxAttrArchive}},
		{Mailbox: "Mine"},
		{Mailbox: "Bin", Attrs: []goimap.MailboxAttr{goimap.MailboxAttrTrash}},
	}
	s := startServer(t, serverConfig{wrap: func(inner imapserver.SessionIMAP4rev2) imapserver.Session {
		return listing{inner, boxes}
	}})
	for _, box := range boxes {
		s.create(t, box.Mailbox)
	}
	roles := func(line string) []mail.Role {
		var out []mail.Role
		for _, f := range listed(t, s, line) {
			out = append(out, f.Role)
		}
		return out
	}
	for line, want := range map[string][]mail.Role{
		// The named folder takes the role from the one the server gave it to.
		`folders.roles = { archive = "Mine" }`: {mail.RoleAll, mail.RoleNone, mail.RoleArchive, mail.RoleTrash},
		`folders.roles = { junk = "Bin" }`:     {mail.RoleAll, mail.RoleArchive, mail.RoleNone, mail.RoleJunk},
		// Naming the folder of all mail as the archive says nothing new.
		`folders.roles = { archive = "Everything" }`: {mail.RoleAll, mail.RoleNone, mail.RoleNone, mail.RoleTrash},
	} {
		if got := roles(line); !slices.Equal(got, want) {
			t.Errorf("%s: roles = %v, want %v", line, got, want)
		}
	}
}

func TestCheckIntervalPacesPolling(t *testing.T) {
	s := startServer(t, serverConfig{})
	events, err := connect(t, s, `check-interval = "1s"`).Watch(testContext(t), "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	s.deliver(t, "INBOX", letter("new"))
	select {
	case event := <-events:
		if event != (mail.Arrived{Folder: "INBOX", Count: 1}) {
			t.Errorf("event = %#v", event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing within five intervals")
	}
}

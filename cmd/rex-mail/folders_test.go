package main

import (
	"os"
	"strings"
	"testing"

	"rex-mail/internal/mail"
)

func TestArchiveGoesWhereTheConfigSays(t *testing.T) {
	configFile := server(t)
	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	configured := strings.Replace(string(data), "password.command",
		"folders = { aliases = { Mailing = \"Lists\" }, roles = { archive = \"Mailing\" } }\npassword.command", 1)
	if err := os.WriteFile(configFile, []byte(configured), 0o600); err != nil {
		t.Fatal(err)
	}
	a := open(configFile, "")
	a.await(t, "Build failed on main", "Mailing")

	a.press("e")
	onServer(t, configFile, "Lists", holds("Build failed on main", 0))
	onServer(t, configFile, "INBOX", lacks("Build failed on main"))
	onServer(t, configFile, "Archive", lacks("Build failed on main"))
	onServer(t, configFile, "INBOX", holds("Lunch on Friday? 🍜", mail.Flags(0)))
}

func TestWhichFoldersAreJunk(t *testing.T) {
	for _, tt := range []struct {
		folder mail.Folder
		want   bool
	}{
		{mail.Folder{Name: "Unwanted", Role: mail.RoleJunk}, true},
		{mail.Folder{Name: "Junk"}, true},
		{mail.Folder{Name: "INBOX.spam"}, true},
		{mail.Folder{Name: "Junk E-mail"}, true},
		{mail.Folder{Name: "Bulk Mail"}, true},
		{mail.Folder{Name: "Junk/2026"}, true},
		{mail.Folder{Name: "Junk Messages"}, true},
		{mail.Folder{Name: "Unwanted", Alias: "Junk"}, true},
		{mail.Folder{Name: "INBOX", Role: mail.RoleInbox}, false},
		{mail.Folder{Name: "Junkyard"}, false},
		{mail.Folder{Name: "Lists/antispam"}, false},
	} {
		if got := uiFolders(0, []mail.Folder{tt.folder}); len(got) != 1 || got[0].Junk != tt.want {
			t.Errorf("%+v: %+v", tt.folder, got)
		}
	}
}

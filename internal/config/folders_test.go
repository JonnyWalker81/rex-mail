package config_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
)

func TestFolderNamesResolveToTheServers(t *testing.T) {
	got := only(t, minimal+`default-folder = "Sent"
check-interval = "5m"
[account.folders]
order = ["INBOX", "Sent", "[Gmail]/Spam"]
only = ["Sent", "INBOX"]
hide = ["Spam"]
aliases = { Sent = "[Gmail]/Sent Mail", Spam = "[Gmail]/Spam" }
roles = { sent = "Sent", junk = "[Gmail]/Spam", archive = "Old" }
`)
	want := config.Folders{
		Order:   []string{"INBOX", "[Gmail]/Sent Mail", "[Gmail]/Spam"},
		Only:    []string{"[Gmail]/Sent Mail", "INBOX"},
		Hide:    []string{"[Gmail]/Spam"},
		Aliases: map[string]string{"[Gmail]/Sent Mail": "Sent", "[Gmail]/Spam": "Spam"},
		Roles:   map[string]mail.Role{"[Gmail]/Sent Mail": mail.RoleSent, "[Gmail]/Spam": mail.RoleJunk, "Old": mail.RoleArchive},
	}
	if !reflect.DeepEqual(got.Folders, want) {
		t.Errorf("folders = %+v, want %+v", got.Folders, want)
	}
	if got.DefaultFolder != "[Gmail]/Sent Mail" || got.CheckInterval != 5*time.Minute {
		t.Errorf("default %q, interval %v", got.DefaultFolder, got.CheckInterval)
	}
}

func TestRejectsFolderSettings(t *testing.T) {
	for line, want := range map[string]string{
		`folders.aliases = { A = "x", B = "x" }`:        `"A" and "B" both name "x"`,
		`folders.aliases = { A = "" }`:                  "empty name",
		`folders.roles = { archive = "x", junk = "x" }`: `"x" is both archive and junk`,
		`folders.roles = { inbox = "x" }`:               "inbox",
		`folders.sort = ["x"]`:                          "sort",
		`check-interval = "often"`:                      "check-interval",
		`check-interval = "10ms"`:                       "check-interval",
	} {
		_, err := load(t, minimal+line+"\n")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", line, err, want)
		}
	}
}

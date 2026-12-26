package main

import (
	"os"
	"strings"
	"testing"

	"rex-mail/internal/mail"
)

func TestArchiveGoesWhereTheConfigSays(t *testing.T) {
	accounts := server(t)
	data, err := os.ReadFile(accounts)
	if err != nil {
		t.Fatal(err)
	}
	configured := strings.Replace(string(data), "password.command",
		"folders = { aliases = { Mailing = \"Lists\" }, roles = { archive = \"Mailing\" } }\npassword.command", 1)
	if err := os.WriteFile(accounts, []byte(configured), 0o600); err != nil {
		t.Fatal(err)
	}
	a := open(accounts, "")
	a.await(t, "Build failed on main", "Mailing")

	a.press("e")
	onServer(t, accounts, "Lists", holds("Build failed on main", 0))
	onServer(t, accounts, "INBOX", lacks("Build failed on main"))
	onServer(t, accounts, "Archive", lacks("Build failed on main"))
	onServer(t, accounts, "INBOX", holds("Lunch on Friday? 🍜", mail.Flags(0)))
}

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

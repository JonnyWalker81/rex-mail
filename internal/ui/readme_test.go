package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestTheREADMEListsTheKeysOfTheHelp(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	table := "| Key | Does |\n| --- | --- |\n"
	for _, k := range help {
		table += fmt.Sprintf("| `%s` | %s |\n", k.keys, k.does)
	}
	if !strings.Contains(string(readme), "<!-- keys -->\n"+table+"<!-- /keys -->") {
		t.Errorf("the key table in README.md is not the help's. It should be:\n%s", table)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"rex-mail/internal/mail"
)

// listed runs --list-unread --json on the config file.
func listed(t *testing.T, configFile string, flags ...string) []unreadMessage {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := append([]string{"--list-unread", "--json", "--config", configFile}, flags...)
	if done, status := command(args, &stdout, &stderr); !done || status != 0 {
		t.Fatalf("%v: status %d, %s", args, status, stderr.String())
	}
	var out []unreadMessage
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s", err, stdout.String())
	}
	return out
}

func subjectOf(t *testing.T, messages []unreadMessage, subject string) unreadMessage {
	t.Helper()
	for _, m := range messages {
		if m.Subject == subject {
			return m
		}
	}
	t.Fatalf("no %q among %+v", subject, messages)
	return unreadMessage{}
}

// identity is a listed message as the option "message" and the method "goto"
// take it.
func identity(m unreadMessage) string {
	return fmt.Sprintf(`{"account":%q,"folder":%q,"uidvalidity":%d,"uid":%d}`, m.Account, m.Folder, m.UIDValidity, m.UID)
}

func TestListsTheUnreadMailOfEveryAccount(t *testing.T) {
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	deliver(t, second, "INBOX", "Hello \x1b]0;pwned\x07 there")

	all := listed(t, configFile)
	if len(all) != 12 {
		t.Fatalf("%d messages, want 5 and 7", len(all))
	}
	if m := subjectOf(t, all, "Only on the second"); m.Account != "other" || m.Folder != "INBOX" || m.UID == 0 || m.From != "Late" {
		t.Errorf("listed as %+v", m)
	}
	for i, m := range all {
		if i > 0 && m.Date.After(all[i-1].Date) {
			t.Errorf("not newest first: %v after %v", m.Date, all[i-1].Date)
		}
		if strings.ContainsAny(m.Subject+m.From, "\x1b\x07") {
			t.Errorf("control characters in %q", m.Subject)
		}
	}
	if few := listed(t, configFile, "--limit", "3"); len(few) != 3 {
		t.Errorf("--limit 3 gave %d", len(few))
	}
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
}

func TestABlockCreatedForAMessageShowsItAndReadsIt(t *testing.T) {
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	want := subjectOf(t, listed(t, configFile), "Only on the second")

	a := open(configFile, `{"message":`+identity(want)+`,"view":"reader"}`)
	defer a.Close()
	a.await(t, "other", "Subject: Only on the second", "Just in.", "Inbox · 5 unread")
	inboxOf(t, second, holds("Only on the second", mail.Seen))
}

func TestGoToShowsAMessageInABlockThatIsOpen(t *testing.T) {
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	all := listed(t, configFile)
	a := open(configFile, "")
	defer a.Close()
	a.await(t, "Build failed on main", "live")

	a.call(t, "goto", identity(subjectOf(t, all, "Only on the second")))
	a.await(t, "Subject: Only on the second", "Inbox · 5 unread")
	a.call(t, "goto", identity(subjectOf(t, all, "Lunch on Friday? 🍜")))
	a.await(t, "Subject: Lunch on Friday?", "Inbox · 4 unread")
	onServer(t, configFile, "INBOX", holds("Lunch on Friday? 🍜", mail.Seen))
	// What the screen selected on the way is not read.
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
}

// said waits for the fake rex to have recorded want.
func (a testApp) said(t *testing.T, record, want string) string {
	t.Helper()
	var got []byte
	a.until(t, "rex to be told "+want, func() bool {
		got, _ = os.ReadFile(record)
		return strings.Contains(string(got), want)
	})
	return string(got)
}

func TestPoppingOutAsksRexForABlockOnTheMessage(t *testing.T) {
	record := fakeRex(t)
	a := open(server(t), "")
	defer a.Close()
	a.await(t, "Build failed on main", "live")
	newest := subjectOf(t, listed(t, a.app.mail.(*mailBackend).file), "Build failed on main")

	a.press("f")
	got := a.said(t, record, "--args\n{")
	want := fmt.Sprintf(`{"float":true,"options":{"message":{"account":"dev","folder":"INBOX","uidvalidity":%d,"uid":%d},"view":"reader"}}`,
		newest.UIDValidity, newest.UID)
	if !strings.Contains(got, want) {
		t.Errorf("rex was told\n%s\nwant %s", got, want)
	}
}

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rex-mail/internal/mail"
	"rex-mail/internal/rexplugin"
)

// openBlock creates a block that keeps its place under stateDir, or restores it.
func openBlock(configFile, stateDir string, restored bool) testApp {
	posted := make(chan func(), 64)
	settings, _ := json.Marshal(map[string]string{"config": configFile})
	info := rexplugin.BlockInfo{ID: "block:test", StateDir: stateDir, Restored: restored, Post: func(f func()) { posted <- f }}
	a := testApp{app: newApp(info, newMailBackend(&connections{}, settings, nil), log.New(io.Discard, "", 0)), posted: posted}
	a.Resize(size)
	return a
}

func TestARestoredBlockIsWhereItWas(t *testing.T) {
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	stateDir := t.TempDir()

	a := openBlock(configFile, stateDir, false).hurried()
	a.await(t, "Build failed on main", "live")
	a.press("]") // to the account "other"
	a.await(t, "Only on the second")
	a.press("jj") // past two messages
	a.await(t, "Inbox · 4 unread")
	a.press("u\r") // Enter reads it after all, then u again
	a.press("u")
	a.await(t, "Inbox · 5 unread", "Lunch on Friday")
	a.Close()

	file := a.app.saved
	info, err := os.Stat(string(file))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the state file has mode %o", info.Mode().Perm())
	}
	data, _ := os.ReadFile(string(file))
	for _, private := range []string{"Lunch", "example.org", "dev-password"} {
		if strings.Contains(string(data), private) {
			t.Errorf("the state file holds %q: %s", private, data)
		}
	}

	b := openBlock(configFile, stateDir, true).hurried()
	defer b.Close()
	b.await(t, "other", "Inbox · 5 unread", "Subject: Lunch on Friday")
	b.lookFor()
	if place, ok := b.model.Place(); !ok || place != a.kept {
		t.Errorf("restored to %+v, want %+v", place, a.kept)
	}
	inboxOf(t, second, holds("Lunch on Friday? 🍜", mail.Flags(0)))
}

func TestARestoreOfWhatIsGoneFallsBack(t *testing.T) {
	for name, tt := range map[string]struct {
		place string
		want  []string
	}{
		"the message": {`{"account":"dev","folder":"Projects/rex","uidvalidity":1,"uid":999,"view":"reader"}`,
			[]string{"Block protocol notes", "j/k move"}},
		"the folder":  {`{"account":"dev","folder":"Nowhere","uidvalidity":1,"uid":1}`, []string{"Build failed on main"}},
		"the account": {`{"account":"gone","folder":"INBOX","uidvalidity":1,"uid":1,"view":"reader"}`, []string{"Build failed on main", "j/k move"}},
		"the file":    {`{`, []string{"Build failed on main"}},
	} {
		t.Run(name, func(t *testing.T) {
			configFile := server(t)
			stateDir := t.TempDir()
			file := placeFileOf(stateDir, "block:test")
			if err := os.MkdirAll(filepath.Dir(string(file)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(string(file), []byte(tt.place), 0o600); err != nil {
				t.Fatal(err)
			}
			a := openBlock(configFile, stateDir, true)
			defer a.Close()
			a.await(t, append(tt.want, "live")...)
			onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
		})
	}
}

func TestAClosedBlockForgetsItsPlace(t *testing.T) {
	stateDir := t.TempDir()
	a := openBlock(server(t), stateDir, false)
	a.await(t, "Build failed on main")
	a.Close()
	if _, ok := a.app.saved.load(); !ok {
		t.Fatal("stopping the plugin lost the place")
	}
	a.app.Discard()
	if _, ok := a.app.saved.load(); ok {
		t.Error("the place is still there")
	}
}

func TestARestoredBlockOfOneMessageIsStillOneAndMarksNothing(t *testing.T) {
	configFile := server(t)
	stateDir := t.TempDir()
	newest := subjectOf(t, listed(t, configFile), "dev", "Build failed on main")
	options := fmt.Sprintf(`{"only":true,"message":{"account":"dev","folder":"INBOX","uidvalidity":%d,"uid":%d}}`,
		newest.UIDValidity, newest.UID)

	a := open(configFile, options)
	a.app.saved = placeFileOf(stateDir, "block:test")
	a.await(t, "Subject: Build failed on main", "q close")
	a.renderUntil(t, "\x1b]2;Build failed on main\x07")
	a.until(t, "the place to be saved", func() bool { _, ok := a.app.saved.load(); return ok })
	a.Close()
	if _, err := a.Call("goto", []byte(options)); err == nil {
		t.Error("a block of one message took another")
	}

	b := openBlock(configFile, stateDir, true)
	defer b.Close()
	b.await(t, "Subject: Build failed on main", "q close")
	if screen := b.screen(); strings.Contains(screen, "Archive") {
		t.Errorf("the folders are on screen\n%s", screen)
	}
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
}

func TestABlockOfOneMessageClosesItselfAfterArchiving(t *testing.T) {
	record := fakeRex(t)
	configFile := server(t)
	newest := subjectOf(t, listed(t, configFile), "dev", "Build failed on main")
	a := open(configFile, fmt.Sprintf(`{"only":true,"message":{"account":"dev","folder":"INBOX","uidvalidity":%d,"uid":%d}}`,
		newest.UIDValidity, newest.UID))
	defer a.Close()
	a.await(t, "Subject: Build failed on main", "e archive")
	a.press("e")
	a.said(t, record, `{"block":"block:test"}`)
	onServer(t, configFile, "Archive", holds("Build failed on main", 0))
}

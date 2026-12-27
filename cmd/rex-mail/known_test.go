package main

import (
	"encoding/json"
	"fmt"
	"testing"

	"rex-mail/internal/devimap"
	"rex-mail/internal/rexplugin"
	"rex-mail/internal/ui"
)

// near is a server that is slow in nothing, but counts.
var near = devimap.Far{Messages: 60, Folders: 12}

func popped(uid int) string {
	return fmt.Sprintf(`{"message":{"account":"a0","folder":"INBOX","uidvalidity":1,"uid":%d},"view":"reader"}`, uid)
}

func TestASecondBlockShowsWhatIsKnownWithoutTheServer(t *testing.T) {
	servers, configFile := farAccounts(t, 1, near)
	shared := &connections{}
	first := openWith(shared, configFile, "")
	first.await(t, "Message 60 ", "The body of message 60.", "Inbox · 20 unread", "live")
	first.settle(t)

	servers[0].Mute()
	pop := openWith(shared, configFile, popped(60))
	pop.Resize(rexplugin.Size{Columns: 80, Rows: 24})
	pop.await(t, "The body of message 60.")
	pop.press("q")
	pop.await(t, "Message 59 ", "loading…")
	openWith(shared, configFile, "").await(t, "Message 60 ", "Label 05")
}

func TestAMessagePopsOutFromFarDownItsFolder(t *testing.T) {
	_, configFile := farAccounts(t, 1, devimap.Far{Messages: 700, Folders: 4})
	pop := openWith(&connections{}, configFile, popped(100))
	pop.await(t, "The body of message 100.", "›  Sender")
	if place, ok := pop.model.Place(); !ok || place.UID != 100 {
		t.Errorf("at %+v", place)
	}
}

func TestBlocksShareTheConnectionsOfAnAccount(t *testing.T) {
	servers, configFile := farAccounts(t, 1, near)
	shared := &connections{}
	var blocks []testApp
	for range 4 {
		b := openWith(shared, configFile, "")
		b.await(t, "Message 60 ", "Inbox · 20 unread", "live")
		blocks = append(blocks, b)
	}
	// One for calls, one that counts, one on the inbox and one on the folder.
	if most := servers[0].Traffic().Most; most > 4 {
		t.Errorf("%d connections, want 4 at most", most)
	}
	if err := servers[0].Deliver("Fresh from the server"); err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		b.await(t, "Fresh from the server", "Inbox · 21 unread")
	}
	// The watch outlasts the block that began it.
	blocks[0].Close()
	if err := servers[0].Deliver("And another"); err != nil {
		t.Fatal(err)
	}
	blocks[1].await(t, "And another")
}

func TestOnlySoManyFoldersOfAnAccountAreWatched(t *testing.T) {
	servers, configFile := farAccounts(t, 1, near)
	shared := &connections{}
	var blocks []testApp
	for i := range folderWatches {
		b := openWith(shared, configFile, "")
		b.await(t, "Message 60 ")
		b.choose(i)
		b.await(t, "live")
		blocks = append(blocks, b)
	}
	extra := openWith(shared, configFile, "")
	extra.await(t, "Message 60 ")
	extra.choose(folderWatches)
	extra.await(t, "off", "other folders of this account are watched already")
	if most := servers[0].Traffic().Most; most > folderWatches+3 {
		t.Errorf("%d connections, want %d at most", most, folderWatches+3)
	}
	blocks[0].Close()
	extra.await(t, "live")
}

func TestAKnownMessageOfAnAccountThatWasReplacedIsNotShown(t *testing.T) {
	_, second, configFile := twoServers(t)
	settings, _ := json.Marshal(map[string]string{"config": configFile})
	shared := &connections{}
	b := newMailBackend(shared, settings, nil)
	defer b.join("", &member{tell: func(ui.Msg) {}})()
	inbox := b.run(ui.LoadFolders{}).(ui.FoldersLoaded).Folders[0].ID
	row := b.run(ui.LoadFolder{ID: inbox, Limit: 1}).(ui.FolderLoaded).Rows[0]
	open := ui.OpenMessage{Folder: inbox, ID: row.ID}
	for range 2 {
		if msg, ok := b.run(open).(ui.MessageLoaded); !ok {
			t.Fatalf("answered %+v", msg)
		}
	}
	// Another block reads the file, which now has another account.
	if err := second.WriteConfig(configFile); err != nil {
		t.Fatal(err)
	}
	other := newMailBackend(shared, settings, nil)
	defer other.join("", &member{tell: func(ui.Msg) {}})()
	other.run(ui.LoadFolders{})
	if msg, ok := b.run(open).(ui.Failed); !ok || !msg.Stale {
		t.Errorf("answered %+v, want a stale failure", msg)
	}
}

func TestCountsOfAnAccountThatWasLeftAreDropped(t *testing.T) {
	_, second, configFile := twoServers(t)
	settings, _ := json.Marshal(map[string]string{"config": configFile})
	b := newMailBackend(&connections{}, settings, nil)
	defer b.join("", &member{tell: func(ui.Msg) {}})()
	count := b.recount(b.run(ui.LoadFolders{}).(ui.FoldersLoaded))
	if msg, current := count(); !current() || msg.(ui.FoldersLoaded).Uncounted {
		t.Errorf("counts %+v, current %v", msg, current())
	}
	count = b.recount(b.run(ui.LoadFolders{}).(ui.FoldersLoaded))
	if err := second.WriteConfig(configFile); err != nil {
		t.Fatal(err)
	}
	b.run(ui.LoadFolders{})
	if _, current := count(); current() {
		t.Error("the counts of the account before are taken")
	}
}

func TestALoadThatTakesLongSaysWhatItWaitsFor(t *testing.T) {
	servers, configFile := farAccounts(t, 1, near)
	servers[0].StickSignIns(1000)
	openWith(&connections{}, configFile, "").await(t, "Loading… Waiting for 127.0.0.1 to sign in.")
}

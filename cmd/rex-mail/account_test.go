package main

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rex-mail/internal/devimap"
	"rex-mail/internal/mail"
	"rex-mail/internal/rexplugin"
	"rex-mail/internal/ui"
)

// twoServers are two mailboxes that number their messages alike, with a config
// file for the first. The second has one message more.
func twoServers(t *testing.T) (first, second *devimap.Server, configFile string) {
	t.Helper()
	first, configFile = devServer(t)
	second, _ = devServer(t)
	deliver(t, second, "INBOX", "Only on the second")
	return first, second, configFile
}

// inboxOf checks the inbox of a server, whichever the block is on.
func inboxOf(t *testing.T, s *devimap.Server, ok func(map[string]mail.Flags) bool) {
	t.Helper()
	configFile := t.TempDir() + "/config.toml"
	if err := s.WriteConfig(configFile); err != nil {
		t.Fatal(err)
	}
	onServer(t, configFile, "INBOX", ok)
}

func TestACommandDoesNotActOnAnotherAccount(t *testing.T) {
	for _, key := range []string{"d", "e", "u", "s"} {
		t.Run(key, func(t *testing.T) {
			_, second, configFile := twoServers(t)
			a := open(configFile, "")
			a.await(t, "Build failed on main")
			a.settle(t)

			if err := second.WriteConfig(configFile); err != nil {
				t.Fatal(err)
			}
			// The command waits behind the reload, which changes account.
			a.press("\x12")
			a.press(key)
			a.await(t, "Only on the second", "Could not")
			inboxOf(t, second, holds("Build failed on main", 0))
		})
	}
}

func TestAReloadThatChangesAccountClearsWhatWasShown(t *testing.T) {
	_, configFile := devServer(t)
	a := open(configFile, "")
	a.await(t, "Build failed on main")
	a.read(0)
	a.await(t, "The build of main failed")

	file, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	wrong := strings.Replace(string(file), `"dev-password"`, `"another"`, 1)
	if err := os.WriteFile(configFile, []byte(wrong), 0o600); err != nil {
		t.Fatal(err)
	}
	a.press("q")
	a.press("\x12")
	a.await(t, "Sign-in failed")
	for _, old := range []string{"Build failed", "The build of main", "Jürgen", "Projects/rex"} {
		if strings.Contains(a.screen(), old) {
			t.Errorf("%q of the other account is still shown", old)
		}
	}
}

func TestOtherBlocksFollowAChangedAccount(t *testing.T) {
	_, second, configFile := twoServers(t)
	shared := &connections{}
	one, other := openShared(shared, configFile), openShared(shared, configFile)
	one.await(t, "Build failed on main")
	other.await(t, "Build failed on main", "live")
	other.pump(300 * time.Millisecond) // whatever signing in set off is over

	if err := second.WriteConfig(configFile); err != nil {
		t.Fatal(err)
	}
	one.press("\x12")
	one.await(t, "Only on the second")
	other.await(t, "Only on the second")
}

// openShared is open with the connections of other blocks.
func openShared(shared *connections, configFile string) testApp {
	return openWith(shared, configFile, "")
}

// openWith is openShared with the block's options.
func openWith(shared *connections, configFile, options string) testApp {
	posted := make(chan func(), 64)
	settings, _ := json.Marshal(map[string]string{"config": configFile})
	info := rexplugin.BlockInfo{ID: "block:test", Post: func(f func()) { posted <- f }}
	a := testApp{app: newApp(info, newMailBackend(shared, settings, json.RawMessage(options)), log.New(io.Discard, "", 0)), posted: posted}
	a.Resize(size)
	return a
}

// counted passes connections on to address, and counts those that are open.
func counted(t *testing.T, address string) (port int, open *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	open = new(atomic.Int32)
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", address)
			if err != nil {
				from.Close()
				continue
			}
			open.Add(1)
			go func() {
				io.Copy(to, from)
				to.Close()
				open.Add(-1)
			}()
			go func() {
				io.Copy(from, to)
				from.Close()
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port, open
}

func TestAChangedAccountsConnectionIsClosed(t *testing.T) {
	first, second, configFile := twoServers(t)
	port, live := counted(t, first.Addr())
	_, serverPort, _ := net.SplitHostPort(first.Addr())
	through := strings.ReplaceAll(first.Config(), "port = "+serverPort, "port = "+strconv.Itoa(port))
	if err := os.WriteFile(configFile, []byte(through), 0o600); err != nil {
		t.Fatal(err)
	}
	a := open(configFile, "")
	a.await(t, "Build failed on main", "live")
	if live.Load() == 0 {
		t.Fatal("no connection went through")
	}

	if err := second.WriteConfig(configFile); err != nil {
		t.Fatal(err)
	}
	a.press("\x12")
	a.await(t, "Only on the second")
	for deadline := time.Now().Add(5 * time.Second); live.Load() > 0; a.pump(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections of the old account are still open", live.Load())
		}
	}
}

// bothAccounts writes a config file with the account of each server, "dev" for
// the first and "other" for the second.
func bothAccounts(t *testing.T, first, second *devimap.Server, configFile string) {
	t.Helper()
	// Each Config ends with the account "wrong-password", which is left out.
	dev := func(s *devimap.Server) string {
		config := s.Config()
		return config[:strings.LastIndex(config, "[[account]]")]
	}
	_, other, _ := strings.Cut(dev(second), "[[account]]")
	other = strings.Replace(other, `name = "dev"`, `name = "other"`, 1)
	if err := os.WriteFile(configFile, []byte(dev(first)+"[[account]]"+other), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchingAccountKeepsWhatIsOnItsWayToTheAccountItWasAskedOf(t *testing.T) {
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	a := open(configFile, "")
	a.await(t, "Build failed on main", "live")
	var timers []func()
	a.app.after = func(_ time.Duration, f func()) { timers = append(timers, f) }
	held := heldMarks{a.app.mail, make(chan struct{}), make(chan int, 16)}
	a.app.mail = held

	a.press("j") // a mark in flight, and a preview waiting for its timer
	<-held.sizes
	if len(timers) != 1 {
		t.Fatalf("%d timers", len(timers))
	}
	a.press("d]") // and a delete behind it, then the other account
	close(held.release)
	a.await(t, "Only on the second", "other")
	timers[0]()
	a.pump(300 * time.Millisecond)
	if folder, id := a.model.Reading(); id != "" {
		t.Errorf("the old timer opened %s %s", folder, id)
	}

	inboxOf(t, first, lacks("Lunch on Friday? 🍜"))
	for _, subject := range []string{"Build failed on main", "Lunch on Friday? 🍜", "Only on the second"} {
		inboxOf(t, second, holds(subject, 0))
	}
}

func TestAnIDIssuedBeforeASwitchCannotActAfterIt(t *testing.T) {
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	a := open(configFile, "")
	a.await(t, "Build failed on main")
	a.press("\r")
	folder, id := a.model.Reading()
	inboxOf(t, first, holds("Build failed on main", mail.Seen))

	a.press("q]")
	a.await(t, "Only on the second")
	a.app.queue(ui.SetFlag{Folder: folder, ID: id, Flag: ui.FlagStar, On: true})
	a.await(t, "Could not change the message.")
	inboxOf(t, second, holds("Build failed on main", 0))

	// And back again.
	a.press("[")
	a.await(t, "Build failed on main", "Inbox · 4 unread", "live")
}

func TestSwitchingToAnAccountThatCannotSignInAndBack(t *testing.T) {
	a := open(server(t), "")
	a.await(t, "Build failed on main")
	a.Render()
	a.press("]")
	a.await(t, "wrong-password", "Sign-in failed")
	// The title goes on counting the unread mail of the account that was left.
	a.until(t, "the count in the title", func() bool {
		a.Render()
		return a.titled == "📬 Mail (5)"
	})
	a.press("]")
	a.await(t, "Build failed on main", "Inbox · 5 unread")
}

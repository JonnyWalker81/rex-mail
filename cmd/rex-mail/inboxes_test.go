package main

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/devimap"
)

// proxy passes connections on to a server, and can drop them all.
type proxy struct {
	port string

	mu       sync.Mutex
	open     map[net.Conn]bool
	accepted int
}

func newProxy(t *testing.T, s *devimap.Server) *proxy {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	p := &proxy{port: strconv.Itoa(listener.Addr().(*net.TCPAddr).Port), open: map[net.Conn]bool{}}
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", s.Addr())
			if err != nil {
				from.Close()
				continue
			}
			p.mu.Lock()
			p.open[from] = true
			p.accepted++
			p.mu.Unlock()
			go func() {
				io.Copy(to, from)
				to.Close()
				p.mu.Lock()
				delete(p.open, from)
				p.mu.Unlock()
			}()
			go func() {
				io.Copy(from, to)
				from.Close()
			}()
		}
	}()
	return p
}

func (p *proxy) counts() (open, accepted int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.open), p.accepted
}

func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for conn := range p.open {
		conn.Close()
	}
}

// watched is a block on the account "dev", with the inbox of the account
// "other" reached through a proxy, and the blocks that had their tab marked.
type watched struct {
	testApp
	shared *connections
	other  *devimap.Server
	proxy  *proxy
	config string // of the file
	marks  chan string
}

// watching opens the block once edit has had its way with the config file, and
// returns when both inboxes are watched.
func watching(t *testing.T, edit func(config string) string) watched {
	t.Helper()
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	w := watched{other: second, proxy: newProxy(t, second), shared: &connections{}, marks: make(chan string, 16)}
	_, port, _ := net.SplitHostPort(second.Addr())
	w.config = strings.Replace(string(data), "port = "+port, "port = "+w.proxy.port, 1)
	if edit != nil {
		w.config = edit(w.config)
	}
	if err := os.WriteFile(configFile, []byte(w.config), 0o600); err != nil {
		t.Fatal(err)
	}
	w.shared.inboxes.mark = func(_, block string) error { w.marks <- block; return nil }
	w.testApp = openShared(w.shared, configFile)
	t.Cleanup(w.Close)
	w.await(t, "Build failed on main", "live")
	w.until(t, "both inboxes", func() bool { total, _ := w.model.Unread(); return total == 11 })
	return w
}

// until runs posted functions until ok.
func (a testApp) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !ok() {
		select {
		case f := <-a.posted:
			f()
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("never got %s\n%s", what, a.screen())
		}
	}
}

func (w watched) unread(t *testing.T, total int) {
	t.Helper()
	w.until(t, strconv.Itoa(total)+" unread", func() bool { got, _ := w.model.Unread(); return got == total })
}

// marked checks how many times a tab was marked, giving more the time to come.
func (w watched) marked(t *testing.T, times int) {
	t.Helper()
	if times > 0 {
		w.until(t, "a mark", func() bool { return len(w.marks) >= times })
	}
	w.pump(1500 * time.Millisecond)
	if got := len(w.marks); got != times {
		t.Fatalf("marked %d times, want %d", got, times)
	}
}

func TestNewMailInAnotherAccountMarksTheTabOnce(t *testing.T) {
	w := watching(t, nil)
	w.marked(t, 0) // for the mail that was there
	if title := string(w.Render()); !strings.Contains(title, "\x1b]2;Mail (11)\x07") {
		t.Errorf("the title does not have the unread mail of both accounts: %q", title)
	}

	deliver(t, w.other, "INBOX", "Fresh")
	w.unread(t, 12)
	w.marked(t, 1)
	w.press("a")
	if screen := w.screen(); !strings.Contains(screen, "● 7") {
		t.Errorf("the picker does not show the new mail:\n%s", screen)
	}
	// Having looked, it is no longer new.
	w.press("j\r")
	w.await(t, "Fresh")
	w.press("a")
	if screen := w.screen(); strings.Contains(screen, "● 7") {
		t.Errorf("the account on screen is still marked new:\n%s", screen)
	}
}

func TestOneMarkHoweverManyBlocks(t *testing.T) {
	w := watching(t, nil)
	second := openShared(w.shared, w.app.mail.(*mailBackend).file)
	t.Cleanup(second.Close)
	second.await(t, "Build failed on main", "live")
	deliver(t, w.other, "INBOX", "Fresh")
	w.unread(t, 12)
	second.until(t, "12 unread", func() bool { total, _ := second.model.Unread(); return total == 12 })
	w.marked(t, 1)
}

func TestAReconnectMarksOnlyForWhatCameMeanwhile(t *testing.T) {
	w := watching(t, nil)
	reconnected := func() {
		t.Helper()
		_, before := w.proxy.counts()
		w.proxy.cut()
		w.until(t, "a new connection", func() bool { _, now := w.proxy.counts(); return now > before })
	}
	reconnected()
	w.marked(t, 0)

	w.proxy.cut()
	deliver(t, w.other, "INBOX", "While away")
	w.unread(t, 12)
	w.marked(t, 1)
	reconnected()
	w.marked(t, 1)
}

func TestNoMarkWhenTurnedOff(t *testing.T) {
	w := watching(t, func(c string) string {
		return strings.Replace(c, "[[account]]", "[notify]\nnew_mail = \"off\"\n\n[[account]]", 1)
	})
	deliver(t, w.other, "INBOX", "Fresh")
	w.unread(t, 12) // the count follows all the same
	w.marked(t, 0)
}

// An account that is not to be notified of is left alone until it is shown.
func TestAnAccountWithoutNotifyIsNotSignedInto(t *testing.T) {
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	asked := filepath.Join(t.TempDir(), "asked")
	_, other, _ := strings.Cut(string(data), `name = "other"`)
	other = strings.Replace(other, `["echo", "dev-password"]`, `["/bin/sh", "-c", "touch '`+asked+`'; echo dev-password"]`, 1)
	before, _, _ := strings.Cut(string(data), `name = "other"`)
	if err := os.WriteFile(configFile, []byte(before+"name = \"other\"\nnotify = false"+other), 0o600); err != nil {
		t.Fatal(err)
	}
	a := open(configFile, "")
	t.Cleanup(a.Close)
	a.await(t, "Build failed on main", "live")
	a.until(t, "the inbox", func() bool { _, watched := a.model.Unread(); return watched })
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		select {
		case f := <-a.posted:
			f()
		case <-time.After(20 * time.Millisecond):
		}
	}
	if _, err := os.Stat(asked); err == nil {
		t.Error("its password command was run")
	}
	a.press("a")
	if picker := a.screen(); !regexp.MustCompile(`other .*not watched │`).MatchString(picker) {
		t.Errorf("the picker does not say that it has no count\n%s", picker)
	}
	// Once it is on screen, its unread mail is counted like that of any other.
	a.press("q")
	a.press("]")
	a.await(t, " other  ", "Inbox · 6 unread")
	a.press("a")
	if picker := a.screen(); !regexp.MustCompile(`✓ other .* 6 │`).MatchString(picker) {
		t.Errorf("the picker does not count it\n%s", picker)
	}
}

func TestOldMailMovedIntoAnInboxIsNotNew(t *testing.T) {
	w := watching(t, nil)
	client, err := imapclient.DialInsecure(w.other.Addr(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Login("dev@example.org", "dev-password").Wait(); err != nil {
		t.Fatal(err)
	}
	message := "Subject: From last week\r\n\r\nOld.\r\n"
	command := client.Append("INBOX", int64(len(message)), &imap.AppendOptions{Time: time.Now().AddDate(0, 0, -7)})
	command.Write([]byte(message))
	command.Close()
	if _, err := command.Wait(); err != nil {
		t.Fatal(err)
	}
	w.unread(t, 12)
	w.marked(t, 0)
}

func TestARefusedSignInIsNotTriedAgain(t *testing.T) {
	w := watching(t, nil)
	before := w.config
	// A password that the server refuses, for the account in the background.
	head, tail, _ := strings.Cut(before, `name = "other"`)
	wrong := head + `name = "other"` + strings.Replace(tail, "dev-password", "wrong", 1)
	file := w.app.mail.(*mailBackend).file
	if err := os.WriteFile(file, []byte(wrong), 0o600); err != nil {
		t.Fatal(err)
	}
	_, attempts := w.proxy.counts()
	w.press("\x12")
	w.until(t, "the sign-in", func() bool { _, now := w.proxy.counts(); return now > attempts })
	w.press("\x12")
	w.pump(2500 * time.Millisecond)
	if open, now := w.proxy.counts(); now != attempts+1 || open != 0 {
		t.Errorf("%d attempts and %d connections open, want 1 and 0", now-attempts, open)
	}
	w.marked(t, 0)
}

func TestAReloadDropsTheWatchOfARemovedAccount(t *testing.T) {
	w := watching(t, nil)
	if open, _ := w.proxy.counts(); open != 1 {
		t.Fatalf("%d connections to the account in the background, want 1", open)
	}
	head := w.config[:strings.LastIndex(w.config, "[[account]]")]
	if err := os.WriteFile(w.app.mail.(*mailBackend).file, []byte(head), 0o600); err != nil {
		t.Fatal(err)
	}
	w.press("\x12")
	w.until(t, "the watch to close", func() bool { open, _ := w.proxy.counts(); return open == 0 })
	w.unread(t, 5)
}

func TestNoTextOfAMessageReachesRex(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "record")
	script := "#!/bin/sh\nfor a; do echo \"$a\"; done >>'" + record + "'\n" +
		`case "$4" in client.list) echo '{"clients":[{"client_id":"client:app"}]}';; *) echo '{}';; esac` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "rex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("REX_SERVER", "unix:///tmp/this-server.sock")

	w := watching(t, nil)
	done := make(chan error, 1)
	w.shared.inboxes.mu.Lock()
	w.shared.inboxes.mark = func(session, block string) error {
		err := markTab(session, block)
		done <- err
		return err
	}
	w.shared.inboxes.mu.Unlock()
	const subject = "PAYLOAD \x1b]9;x\x07; \x1b\\"
	deliver(t, w.other, "INBOX", subject)
	w.until(t, "the mark", func() bool { return len(done) > 0 })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	want := "--autostart=false\napi\ncall\nclient.list\n" + `{"kinds":["app"]}` + "\n" +
		"--autostart=false\napi\ncall\nclient.perform\n" +
		`{"action":"client.tab.unread","args":{"block_id":"block:test","session_id":"","unread":true},"block_id":"block:test","client_id":"client:app","session_id":""}` + "\n"
	if string(got) != want {
		t.Errorf("rex was run as %q, want %q", got, want)
	}
	if out := string(w.Render()); strings.Contains(out, "PAYLOAD") {
		t.Errorf("the terminal of a block on another account was sent the subject: %q", out)
	}
}

// call runs a block method as the plugin does, from JSON arguments.
func (a testApp) call(t *testing.T, method, args string) {
	t.Helper()
	if _, err := a.app.Call(method, json.RawMessage(args)); err != nil {
		t.Fatalf("%s %s: %v", method, args, err)
	}
}

func TestAPauseHoldsBackTheMarkForGood(t *testing.T) {
	w := watching(t, nil)
	w.call(t, "pause", `{"for":"1h"}`)
	w.await(t, "mark paused until ")
	// A reload of the config file keeps the pause.
	w.press("\x12")
	deliver(t, w.other, "INBOX", "While paused")
	w.unread(t, 12)
	w.marked(t, 0)

	w.call(t, "pause", `{"for":"off"}`)
	w.marked(t, 0) // what arrived meanwhile is not marked for
	if screen := w.screen(); strings.Contains(screen, "paused") {
		t.Errorf("still says paused:\n%s", screen)
	}
	deliver(t, w.other, "INBOX", "After")
	w.unread(t, 13)
	w.marked(t, 1)
}

func TestAPauseEnds(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 10, 0, 0, time.UTC)
	for choice, want := range map[string]time.Time{
		"30m":      now.Add(30 * time.Minute),
		"1h":       now.Add(time.Hour),
		"tomorrow": time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC),
		"off":      {},
	} {
		if got, err := pauseUntil(choice, now); err != nil || !got.Equal(want) {
			t.Errorf("pauseUntil(%q) = %v, %v, want %v", choice, got, err, want)
		}
	}
}

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/config"
	"rex-mail/internal/devimap"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
	"rex-mail/internal/render"
	"rex-mail/internal/rexplugin"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

var size = rexplugin.Size{Columns: 120, Rows: 30}

// testApp runs an app the way the plugin does: one goroutine, this one, for its
// methods and its posted functions.
type testApp struct {
	*app
	posted chan func()
}

// server starts an IMAP server with made-up mail and writes the config file
// for it.
// patience is how long a test waits for what it expects. It is only spent when
// a test fails, and a loaded machine, such as a shared CI runner, can take
// several seconds over what takes this one a few milliseconds.
const patience = 40 * time.Second

func server(t *testing.T) (configFile string) {
	t.Helper()
	_, configFile = devServer(t)
	return configFile
}

// open creates a block as the plugin does, on the config file at path.
func open(path, options string) testApp {
	posted := make(chan func(), 64)
	settings, _ := json.Marshal(map[string]string{"config": path})
	mail := newMailBackend(&connections{}, settings, json.RawMessage(options))
	info := rexplugin.BlockInfo{ID: "block:test", Post: func(f func()) { posted <- f }}
	a := testApp{app: newApp(info, mail, log.New(io.Discard, "", 0)), posted: posted}
	a.Resize(size)
	return a
}

func (a testApp) screen() string {
	a.Shown()
	return ui.View(a.model, a.app.size).Text()
}

// await runs posted functions until the screen holds every one of want.
func (a testApp) await(t *testing.T, want ...string) {
	t.Helper()
	timeout := time.After(patience)
	for {
		screen := a.screen()
		missing := ""
		for _, w := range want {
			if !strings.Contains(screen, w) {
				missing = w
			}
		}
		if missing == "" {
			return
		}
		select {
		case f := <-a.posted:
			f()
		case <-timeout:
			t.Fatalf("never showed %q\n%s", missing, screen)
		}
	}
}

// settle runs posted functions until no listing is on its way.
func (a testApp) settle(t *testing.T) {
	t.Helper()
	timeout := time.After(patience)
	for strings.Contains(a.screen(), "loading…") {
		select {
		case f := <-a.posted:
			f()
		case <-timeout:
			t.Fatalf("still loading\n%s", a.screen())
		}
	}
}

// press types input, which the app sees as one read from its terminal.
func (a testApp) press(input string) {
	var d term.Decoder
	for _, msg := range d.Feed([]byte(input)) {
		a.Input(msg)
	}
}

// choose moves from the message list to the folder that is n below the
// selected one, and back.
func (a testApp) choose(n int) {
	a.press("h" + strings.Repeat("j", n) + "l")
}

// read goes back to the list from the reader, if it is there, and opens the
// message n below the newest one.
func (a testApp) read(n int) {
	if strings.Contains(a.screen(), "j/k scroll") {
		a.press("q")
	}
	a.press("g" + strings.Repeat("j", n) + "\r")
}

func TestShowsTheFoldersAndMessagesOfTheAccount(t *testing.T) {
	a := open(server(t), "")
	a.await(t, "Inbox · 5 unread", "Archive", "Projects/rex", "Trash",
		"Build failed on main", "Jürgen Müller", "Grüße aus Köln", "📎 Your invoice for December")

	a.choose(1)
	a.await(t, "Old news", "Alan Turing")
}

// styleOf is the style of the first cell of text on the screen.
func (a testApp) styleOf(t *testing.T, text string) uv.Style {
	t.Helper()
	screen := ui.View(a.model, a.app.size)
	for y, line := range strings.Split(screen.Text(), "\n") {
		if before, _, ok := strings.Cut(line, text); ok {
			return screen.Cell(term.Width(before), y).Style
		}
	}
	t.Fatalf("%q is not on screen\n%s", text, screen.Text())
	return uv.Style{}
}

// samples opens a block on the folder of sample messages, newest first.
func samples(t *testing.T) testApp {
	t.Helper()
	a := open(server(t), "")
	a.Resize(rexplugin.Size{Columns: 120, Rows: 60})
	a.await(t, "Build failed on main")
	a.choose(6)
	a.await(t, "Faster builds, fewer surprises")
	return a
}

func TestReadsMessages(t *testing.T) {
	a := open(server(t), "")
	a.Resize(rexplugin.Size{Columns: 120, Rows: 60})
	a.await(t, "Build failed on main")

	a.read(0)
	a.await(t, "From:    CI <ci@example.org>", "To:      dev@example.org", "Subject: Build failed on main",
		"The build of main failed in the test step.")

	// Both versions: the HTML one.
	a.read(2)
	a.await(t, "The HTML version.")

	// Quoted-printable ISO 8859-1.
	a.read(3)
	a.await(t, "Schöne Grüße aus Köln!")

	a.read(4)
	a.await(t, "Your invoice is attached.", "Attachments:", "invoice-2026-12.pdf  1.7 KB", "Übersicht.csv  22 B")

	a.read(6)
	a.await(t, "The offsite", "Forty photos are online & ready.", "See them")
	if screen := a.screen(); strings.Contains(screen, "color: red") || strings.Contains(screen, "<p>") {
		t.Errorf("markup is shown\n%s", screen)
	}
}

func TestReadsAnHTMLNewsletterAsStyledText(t *testing.T) {
	a := samples(t)
	a.read(0)
	a.await(t, "Faster builds, fewer surprises", "clean build from nine minutes to", "• Hash the inputs, not the clock.")
	if a.styleOf(t, "content instead").Attrs&uv.AttrBold == 0 {
		t.Error("the strong word is not bold")
	}
	if style := a.styleOf(t, "two."); style.Fg != color.Color(color.RGBA{R: 0xd9, G: 0x30, B: 0x25, A: 0xFF}) {
		t.Errorf("the red word is drawn as %+v", style)
	}
	if strings.Contains(a.screen(), "Preheader") {
		t.Errorf("hidden text is shown\n%s", a.screen())
	}
}

// renderUntil runs posted functions until the bytes rendered since the call hold
// want, and returns them.
func (a testApp) renderUntil(t *testing.T, want string) string {
	t.Helper()
	var out strings.Builder
	timeout := time.After(patience)
	for {
		out.Write(a.Render())
		if strings.Contains(out.String(), want) {
			return out.String()
		}
		select {
		case f := <-a.posted:
			f()
		case <-timeout:
			t.Fatalf("never rendered %q\n%s", want, a.screen())
		}
	}
}

func TestShowsAnInlineImageAndFreesIt(t *testing.T) {
	a := samples(t)
	a.read(1)
	out := a.renderUntil(t, "\U0010EEEE")
	upload := regexp.MustCompile("\x1b_Ga=T,U=1,f=100,i=(\\d+),").FindStringSubmatch(out)
	if upload == nil {
		t.Fatalf("no image was sent: %q", out)
	}
	// Another folder closes the message.
	a.press("qhk")
	a.renderUntil(t, "\x1b_Ga=d,d=I,i="+upload[1]+",")
}

// writeProgram writes a script to run. No program can start meanwhile: it would
// have the file open for writing until it runs, and Linux runs no such file.
func writeProgram(t *testing.T, path, script string) {
	t.Helper()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

// fakeRex puts a rex on PATH that records how it was run, and returns that
// record.
func fakeRex(t *testing.T) (record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	script := "#!/bin/sh\n{ echo \"$REX_SERVER $REX_BLOCK\"; for a; do echo \"$a\"; done; } >>'" + record + "'\n"
	writeProgram(t, filepath.Join(dir, "rex"), script)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("REX_SERVER", "unix:///tmp/this-server.sock")
	return record
}

func TestOpensALinkOnTheBlocksServerWithoutAShell(t *testing.T) {
	record := fakeRex(t)
	const link = "https://example.org/a?x=$(touch+/tmp/no)&y=;id"
	if msg := openLink("block:7", ui.OpenLink{URL: link}).(ui.Opened); msg.Err != nil {
		t.Fatal(msg.Err)
	}
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if want := "unix:///tmp/this-server.sock block:7\n--autostart=false\nopen\n" + link + "\n"; string(got) != want {
		t.Errorf("rex was run as %q, want %q", got, want)
	}
}

func TestDoesNotAskRexToForwardAPort(t *testing.T) {
	record := fakeRex(t)
	for _, link := range []string{
		"http://localhost:8080/admin",
		"http://127.0.0.1/",
		"http://[::1]:9/",
		"http://app.localhost./",
		"http://LocalHost/",
		"http://[::ffff:127.0.0.1]/",
		"http://10.0.0.8/",
		"http://100.64.0.1/",
		"http://intranet/",
		// Other spellings of an address on this machine.
		"http://127.1/",
		"http://2130706433/",
		"http://0x7f000001/",
		"http://0177.0.0.1/",
		"http://0/",
		"http://１２７.0.0.1/",
		"http://127%E3%80%820%E3%80%820%E3%80%821/",
		// Names that resolve to it.
		"http://localtest.me:3000/",
		"http://api.lvh.me/",
		"http://127.0.0.1.nip.io/",
		"http://app.127-0-0-1.sslip.io/",
		"http://localhost.localdomain/",
		"http://printer.local/",
		// An address that the link carries.
		"https://login.example.org/?redirect_uri=http%3A%2F%2Flocalhost%3A5432%2Fdone",
		"https://login.example.org/?next=http://127.1:5432/",
		"https://login.example.org/?next=//localhost/",
		"https://login.example.org/?next=%5C%5Clocalhost%5Ca",
		"https://login.example.org/?next=localhost:8080",
		"https://login.example.org/?next=127.0.0.1",
		"https://login.example.org/?next=localtest.me/path",
		"https://login.example.org/?next=local%09host:80",
		"https://login.example.org/?next=http%3A%2F%2Flocal%0Ahost%2F",
		"https://login.example.org/?next=http%3A%2F%2F%22%40localhost%2F",
		"https://login.example.org/?next=http%253A%252F%252Flocalhost%253A5432",
		"https://login.example.org/?next=http%25253A%25252F%25252Flocalhost",
		"https://login.example.org/?x=%zz&next=http://localhost;",
		"https://login.example.org/?next=https%3A%2F%2Fa.example%2F%3Fto%3Dlocalhost%253A80",
		"https://login.example.org/#http://localhost:5432/",
		"https://login.example.org/#localhost:5432",
		"https://login.example.org/#redirect_uri=http%3A%2F%2Flocalhost%3A5432",
		"https://login.example.org/#/go?to=http%3A%2F%2F%5B%3A%3A1%5D%3A80",
		"https://login.example.org/go/http://localhost:80/",
		"https://login.example.org/?state=%7B%22return%22%3A%22http%3A%5C%2F%5C%2Flocalhost%3A80%22%7D",
		"https://login.example.org/?state=%7B%22to%22%3A%5B%22localhost%3A80%22%5D%7D",
		// Not a web address at all.
		"file:///etc/passwd",
		"javascript:alert(1)",
	} {
		if msg := openLink("block:7", ui.OpenLink{URL: link}).(ui.Opened); msg.Err == nil {
			t.Errorf("%s was opened", link)
		}
	}
	if got, err := os.ReadFile(record); err == nil {
		t.Errorf("rex was run: %s", got)
	}
}

func TestOpensOrdinaryLinks(t *testing.T) {
	fakeRex(t)
	for _, link := range []string{
		"https://example.org/",
		"http://news.example.co.uk:8080/a?b=c#d",
		"https://EXAMPLE.org./x",
		"https://bücher.example/",
		"https://xn--bcher-kva.example/",
		"https://example.xn--p1ai/",
		"https://r1---sn-abc.example.com/video",
		"https://my_bucket.s3.example.com/a.png",
		"https://93.184.216.34/",
		"https://[2606:2800:220:1:248:1893:25c8:1946]/",
		"https://click.example.com/?id=2130706433&page=0&v=1.5&t=12:30&ref=abc:123",
		"https://click.example.com/?utm_source=newsletter&utm_campaign=spring.2024&amount=10.00",
		"https://click.example.com/?next=/account/settings&file=report.pdf",
		"https://click.example.com/?url=https%3A%2F%2Fshop.example.org%2Fitem%3Fsize%3Dm",
		"https://click.example.com/?q=a+b%20c&pct=100%25&email=ada%40example.org",
		"https://click.example.com/?state=%7B%22to%22%3A%22https%3A%2F%2Fexample.org%22%2C%22n%22%3A1%7D",
		"https://example.org//images//a.png#section-1.2",
		"https://click.example.com/?at=2026-12-26T10:00:00.000Z&data=05%7C01%7Cada@example.org%7C0.a~b.c&sig=a=b.c",
		"https://click.example.com/?redirect=https://example.org/x&note=see+https:+why",
		"mailto:ada@example.org?subject=Hello",
	} {
		if msg := openLink("block:7", ui.OpenLink{URL: link}).(ui.Opened); msg.Err != nil {
			t.Errorf("%s: %v", link, msg.Err)
		}
	}
}

func TestCopiesTheFocusedLink(t *testing.T) {
	a := samples(t)
	a.read(0)
	a.await(t, "Read the whole issue")
	a.press("\ty")
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("https://news.example.org/")) + "\x07"
	if out := string(a.Render()); !strings.Contains(out, want) {
		t.Errorf("%q is not in what was written", want)
	}
}

func TestDrawsAPictureOfANewsletter(t *testing.T) {
	browser, err := render.FindBrowser()
	if errors.Is(err, render.ErrNoBrowser) {
		t.Skipf("the picture needs a browser, set REXMAIL_BROWSER: %v", err)
	}
	// One that is installed may still not run, as in a Nix build.
	if _, err := browser.Rasterize(context.Background(), []byte("<p>x</p>"), nil, render.RasterOptions{}); err != nil {
		t.Skipf("the browser cannot run here: %v", err)
	}
	a := samples(t)
	a.Resize(rexplugin.Size{Columns: 120, Rows: 40, CellWidth: 8, CellHeight: 16})
	a.read(0)
	a.await(t, "Read the whole issue")
	a.renderUntil(t, "Read the whole issue")
	a.press("v")
	// The page is longer than one band of 32 rows.
	out := a.renderUntil(t, "\U0010EEEE")
	if n := len(regexp.MustCompile("\x1b_Ga=T,U=1,f=100,i=\\d+,").FindAllString(out, -1)); n < 2 {
		t.Errorf("%d images were sent, want a band for each 32 rows", n)
	}
	// The cursor steps through the links of the picture.
	a.press("\t")
	a.await(t, "→ https://")
	a.press("v")
	a.await(t, "Read the whole issue")
}

// fakeBrowser stands in for the browser with one that never finishes, and
// returns where it writes its process ID.
func fakeBrowser(t *testing.T) (pidFile string) {
	t.Helper()
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	path := filepath.Join(dir, "browser")
	writeProgram(t, path, "#!/bin/sh\necho $$ >'"+pidFile+"'\nexec sleep 60\n")
	t.Setenv("REXMAIL_BROWSER", path)
	return pidFile
}

// running reports whether the process whose ID is in file is there.
func running(t *testing.T, file string, want bool) {
	t.Helper()
	deadline := time.Now().Add(patience)
	for {
		data, err := os.ReadFile(file)
		pid, convErr := strconv.Atoi(strings.TrimSpace(string(data)))
		if err == nil && convErr == nil && (syscall.Kill(pid, 0) == nil) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the browser is not running=%v (%v %v)", want, err, convErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStopsTheBrowserWhenTheMessageIsLeftOrTheBlockCloses(t *testing.T) {
	pidFile := fakeBrowser(t)
	a := samples(t)
	a.read(0)
	a.await(t, "Read the whole issue")
	a.press("v")
	running(t, pidFile, true)
	a.press("qhk") // another folder
	running(t, pidFile, false)

	if err := os.Remove(pidFile); err != nil {
		t.Fatal(err)
	}
	a.press("jl")
	a.await(t, "Faster builds, fewer surprises")
	a.read(0) // the picture mode is remembered
	a.await(t, "Loading images and drawing the mail")
	running(t, pidFile, true)
	a.Close()
	running(t, pidFile, false)
}

func TestSaysWhatToDoWithoutABrowser(t *testing.T) {
	t.Setenv("REXMAIL_BROWSER", filepath.Join(t.TempDir(), "no-browser"))
	a := samples(t)
	a.read(0)
	a.await(t, "Read the whole issue")
	a.press("v")
	a.await(t, "No picture: no Chromium-family browser found", "set REXMAIL_BROWSER", "Read the whole issue")
}

func TestAskingForRemoteImagesDoesNotReachThisMachine(t *testing.T) {
	a := samples(t)
	a.read(4) // the hostile one, with an image on 127.0.0.1
	a.await(t, "[image: Status badge]", "i images")
	a.press("i")
	a.await(t, "Loaded 0 of 1 remote images.", "[image: Status badge]")
}

// onServer waits until folder, as another client lists it, is as ok wants.
func onServer(t *testing.T, configFile, folder string, ok func(map[string]mail.Flags) bool) {
	t.Helper()
	loaded, err := config.Load(configFile)
	if err != nil {
		t.Fatal(err)
	}
	other := imap.New(loaded[0], nil)
	defer other.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		summaries, _, err := other.List(ctx, folder, mail.Page{Limit: 200})
		if err != nil {
			t.Fatalf("%s is not as wanted: %v", folder, err)
		}
		flags := map[string]mail.Flags{}
		for _, s := range summaries {
			flags[s.Subject] = s.Flags
		}
		if ok(flags) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func holds(subject string, want mail.Flags) func(map[string]mail.Flags) bool {
	return func(folder map[string]mail.Flags) bool {
		flags, ok := folder[subject]
		return ok && flags == want
	}
}

func lacks(subject string) func(map[string]mail.Flags) bool {
	return func(folder map[string]mail.Flags) bool {
		_, ok := folder[subject]
		return !ok
	}
}

func TestOpeningMarksAMessageReadOnTheServer(t *testing.T) {
	configFile := server(t)
	a := open(configFile, "")
	a.await(t, "Build failed on main")
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))

	a.read(0)
	onServer(t, configFile, "INBOX", holds("Build failed on main", mail.Seen))
	a.await(t, "Inbox · 4 unread", "The build of main failed")

	a.press("u")
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
}

func TestTriageChangesTheServer(t *testing.T) {
	configFile := server(t)
	a := open(configFile, "")
	a.await(t, "Build failed on main")

	a.press("s") // which reads it too
	onServer(t, configFile, "INBOX", holds("Build failed on main", mail.Seen|mail.Flagged))

	// Twice on and off again, and then away: the server gets them in order.
	a.press("sssse")
	onServer(t, configFile, "Archive", holds("Build failed on main", mail.Seen|mail.Flagged))
	onServer(t, configFile, "INBOX", lacks("Build failed on main"))

	a.press("d")
	onServer(t, configFile, "Trash", holds("Lunch on Friday? 🍜", 0))
	onServer(t, configFile, "INBOX", lacks("Lunch on Friday? 🍜"))

	a.press("mproj\r")
	onServer(t, configFile, "Projects/rex", holds("Design notes", mail.Seen|mail.Flagged))
	onServer(t, configFile, "INBOX", lacks("Design notes"))

	// A fresh block is told the same.
	open(configFile, "").await(t, "Inbox · 3 unread", "▸● Jürgen Müller")
}

func TestLongFoldersLoadInPages(t *testing.T) {
	a := open(server(t), "")
	a.await(t, "Build failed on main")
	a.choose(2)
	a.await(t, "Issue 120")

	// The end of what is listed brings in the page after it.
	for _, oldest := range []string{"Issue 71 ", "Issue 21 ", "Issue 1 "} {
		a.press("G")
		a.await(t, oldest)
		a.settle(t)
	}
}

func TestANewTerminalIsPaintedInFull(t *testing.T) {
	a := open(server(t), "")
	a.await(t, "Build failed on main")
	a.Render()
	a.Resize(size) // the same size on a new stream
	if got := string(a.Render()); !strings.Contains(got, "\x1b[2J") || !strings.Contains(got, "Build failed on main") {
		t.Errorf("repaint is %q", got)
	}
}

func TestAWrongPasswordSaysSo(t *testing.T) {
	a := open(server(t), `{"account":"wrong-password"}`)
	a.await(t, "Sign-in failed. Check the password of account \"wrong-password\"", "Press ctrl+r to try again.")
}

func TestAMissingFileIsNamedAndReadAgain(t *testing.T) {
	configFile := server(t)
	missing := filepath.Join(t.TempDir(), "config.toml")
	a := open(missing, "")
	a.await(t, "rex-mail is not set up", "The file does not exist.", "then press ctrl+r.")
	// A long path wraps.
	if !strings.Contains(strings.ReplaceAll(a.screen(), "\n ", ""), missing) {
		t.Errorf("%s is not named\n%s", missing, a.screen())
	}

	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(missing, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a.press("\x12")
	a.await(t, "Build failed on main")
}

func TestSetupProblems(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(broken, []byte("version = 1\n[[account]]\nname = \"a\"\npasswd = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		path, options, want string
	}{
		"unknown key in the file": {broken, "", "passwd"},
		"unknown account":         {server(t), `{"account":"nobody"}`, `It has no account named "nobody".`},
		"unknown option":          {server(t), `{"acount":"dev"}`, `unknown field "acount"`},
		"relative path":           {"relative/config.toml", "", "not an absolute path"},
	} {
		t.Run(name, func(t *testing.T) {
			open(tt.path, tt.options).await(t, "rex-mail is not set up", tt.want)
		})
	}
}

func TestSearchesTheFolder(t *testing.T) {
	a := open(server(t), "")
	a.await(t, "Build failed on main", "Design notes")

	a.press("/from:grace\r")
	a.await(t, "Search: from:grace · 1 result", "Design notes")
	if strings.Contains(a.screen(), "Build failed") {
		t.Errorf("a message from another sender is listed\n%s", a.screen())
	}
	a.press("\r")
	a.await(t, "The HTML version.")

	a.press("qq")
	a.await(t, "Inbox · 5 unread", "Build failed on main")
}

// devServer is server with the server itself, for a test that reaches into it.
func devServer(t *testing.T) (s *devimap.Server, configFile string) {
	t.Helper()
	s, err := devimap.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	configFile = filepath.Join(t.TempDir(), "config.toml")
	if err := s.WriteConfig(configFile); err != nil {
		t.Fatal(err)
	}
	return s, configFile
}

// deliver appends a message to folder over a connection of its own, as another
// client would.
func deliver(t *testing.T, s *devimap.Server, folder, subject string) {
	t.Helper()
	client, err := imapclient.DialInsecure(s.Addr(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Login("dev@example.org", "dev-password").Wait(); err != nil {
		t.Fatal(err)
	}
	message := "From: Late <late@example.org>\r\nSubject: " + subject + "\r\n\r\nJust in.\r\n"
	command := client.Append(folder, int64(len(message)), nil)
	command.Write([]byte(message))
	command.Close()
	if _, err := command.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestNewMailShowsWithoutAKey(t *testing.T) {
	s, configFile := devServer(t)
	a := open(configFile, "")
	a.await(t, "Build failed on main", "live")
	a.renderUntil(t, "\x1b]2;📬 Mail (5)\x07")

	deliver(t, s, "INBOX", "Fresh from the server")
	a.await(t, "Fresh from the server", "Inbox · 6 unread")
	a.renderUntil(t, "\x1b]2;📬 Mail (6)\x07")

	// Only the folder on screen is watched.
	a.choose(2)
	a.await(t, "Issue 120", "live")
	deliver(t, s, "Lists", "Issue 121")
	a.await(t, "Issue 121")

	s.Close()
	a.await(t, "reconnecting…")
	a.Close()
}

// pump runs what is posted for d.
func (a testApp) pump(d time.Duration) {
	over := time.After(d)
	for {
		select {
		case f := <-a.posted:
			f()
		case <-over:
			return
		}
	}
}

// hurried has the delays that the UI asks for pass ten times as fast, so that a
// test that sees nothing come of them need not wait long.
func (a testApp) hurried() testApp {
	a.app.after = func(d time.Duration, f func()) { time.AfterFunc(d/10, f) }
	return a
}

// lookFor runs a hurried app for longer than it takes a preview to show.
func (a testApp) lookFor() { a.pump(500 * time.Millisecond) }

// clickOn clicks where text is on the screen.
func (a testApp) clickOn(t *testing.T, text string) {
	t.Helper()
	for y, line := range strings.Split(a.screen(), "\n") {
		if before, _, ok := strings.Cut(line, text); ok {
			a.press(fmt.Sprintf("\x1b[<0;%d;%dM", term.Width(before)+1, y+1))
			return
		}
	}
	t.Fatalf("%q is not on screen\n%s", text, a.screen())
}

func TestOpeningABlockLeavesTheNewestMessageUnread(t *testing.T) {
	configFile := server(t)
	a := open(configFile, "")
	a.await(t, "Inbox · 5 unread", "The build of main failed")
	a.pump(1500 * time.Millisecond) // the real delays, end to end
	a.await(t, "Inbox · 5 unread")
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
}

func TestSwitchingFoldersMarksNothing(t *testing.T) {
	configFile := server(t)
	a := open(configFile, "").hurried()
	a.await(t, "The build of main failed")
	a.choose(3) // to Projects/rex, whose one message is unread
	a.await(t, "The handshake comes first.")
	a.lookFor()
	onServer(t, configFile, "Projects/rex", holds("Block protocol notes", 0))

	a.press("hkkkl") // and back
	a.await(t, "The build of main failed")
	a.lookFor()
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
}

func TestMailThatArrivesMarksNothing(t *testing.T) {
	s, configFile := devServer(t)
	a := open(configFile, "").hurried()
	a.await(t, "The build of main failed", "live")
	deliver(t, s, "INBOX", "Fresh from the server")
	a.await(t, "Fresh from the server", "Inbox · 6 unread")
	a.lookFor()
	onServer(t, configFile, "INBOX", holds("Fresh from the server", 0))
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
}

func TestAMessageTheUserSelectsIsRead(t *testing.T) {
	for name, tt := range map[string]struct {
		do      func(*testing.T, testApp)
		subject string
	}{
		"moving onto it":        {func(_ *testing.T, a testApp) { a.press("j") }, "Lunch on Friday? 🍜"},
		"clicking it":           {func(t *testing.T, a testApp) { a.clickOn(t, "Lunch on Friday") }, "Lunch on Friday? 🍜"},
		"entering it":           {func(_ *testing.T, a testApp) { a.press("\r") }, "Build failed on main"},
		"going into the reader": {func(_ *testing.T, a testApp) { a.press("l") }, "Build failed on main"},
	} {
		t.Run(name, func(t *testing.T) {
			configFile := server(t)
			a := open(configFile, "")
			if name != "moving onto it" { // which keeps the real delays, end to end
				a = a.hurried()
			}
			a.await(t, "The build of main failed")
			tt.do(t, a)
			a.await(t, "Inbox · 4 unread")
			onServer(t, configFile, "INBOX", holds(tt.subject, mail.Seen))
		})
	}
}

// heldMarks is a backend that holds back the first request to mark messages
// read, and tells how many each request marks.
type heldMarks struct {
	backend
	release chan struct{}
	sizes   chan int
}

func (h heldMarks) markRead(cmds []ui.SetFlag) []ui.Msg {
	h.sizes <- len(cmds)
	<-h.release
	return h.backend.markRead(cmds)
}

func TestMarksThatPileUpAreMadeTogetherAndInTheirFolder(t *testing.T) {
	configFile := server(t)
	a := open(configFile, "")
	a.await(t, "The build of main failed", "live")
	held := heldMarks{a.app.mail, make(chan struct{}), make(chan int, 16)}
	a.app.mail = held

	a.press("j")
	first := <-held.sizes
	a.press("jjj")
	a.choose(3) // to Projects/rex, whose one message is unread
	close(held.release)
	a.await(t, "Block protocol notes")

	for subject, flags := range map[string]mail.Flags{
		"Lunch on Friday? 🍜":        mail.Seen,
		"Grüße aus Köln":            mail.Seen | mail.Flagged,
		"Your invoice for December": mail.Seen,
	} {
		onServer(t, configFile, "INBOX", holds(subject, flags))
	}
	if rest := <-held.sizes; first != 1 || rest != 2 || len(held.sizes) != 0 {
		t.Errorf("requests marked %d, %d and %d more", first, rest, len(held.sizes))
	}
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
	onServer(t, configFile, "Projects/rex", holds("Block protocol notes", 0))
}

func TestANarrowBlockOpensNothingByItself(t *testing.T) {
	configFile := server(t)
	a := open(configFile, "").hurried()
	a.Resize(rexplugin.Size{Columns: 80, Rows: 24})
	a.await(t, "Build failed on main")
	a.lookFor()
	if folder, id := a.model.Reading(); id != "" {
		t.Errorf("reading %s %s", folder, id)
	}
	onServer(t, configFile, "INBOX", holds("Build failed on main", 0))
}

func TestAConfigThatOthersCanWriteIsNotRead(t *testing.T) {
	configFile := server(t)
	if err := os.Chmod(configFile, 0o620); err != nil {
		t.Fatal(err)
	}
	a := open(configFile, "")
	// Single words: the message holds the path, so where it wraps depends on
	// the length of the temporary directory.
	a.await(t, "rex-mail is not set up", "writable", "chmod")
	t.Log(a.screen())

	// The fix it names, then r.
	if err := os.Chmod(configFile, 0o600); err != nil {
		t.Fatal(err)
	}
	a.press("\x12")
	a.await(t, "Build failed on main")
}

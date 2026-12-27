package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/devimap"
	"rex-mail/internal/devsmtp"
	"rex-mail/internal/mail"
	"rex-mail/internal/rexplugin"
	"rex-mail/internal/ui"
)

// restart is the plugin stopping and starting.
func (w *writing) restart(t *testing.T) {
	t.Helper()
	w.Close()
	w.shared.outbox.close()
	w.start(t)
}

// writing is a block that can write and send mail: an IMAP and an SMTP server,
// a state directory that outlasts the block, and an editor that is a script.
type writing struct {
	testApp
	imap, imap2 *devimap.Server
	smtp        *devsmtp.Server
	smtpGate    *gate
	home        string // of the editor's terminal
	imapGate    *gate
	config      string
	state       string
	shared      *connections
}

// appends is an editor that adds lines to the draft.
func appends(lines ...string) string {
	return `["/bin/sh", "-c", "printf '` + strings.Join(lines, `\\n`) + `\\n' >>\"$0\""]`
}

// writer starts the servers and writes the config file, with the accounts "dev"
// and "second", which send through the same SMTP server, and "receive", which
// cannot send. The compose table is what compose says.
func writer(t *testing.T, compose string, options devsmtp.Options) *writing {
	t.Helper()
	first, _ := devServer(t)
	second, _ := devServer(t)
	smtpServer, err := devsmtp.New("127.0.0.1:0", options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { smtpServer.Close() })
	w := &writing{imap: first, imap2: second, smtp: smtpServer, state: t.TempDir(), home: t.TempDir(), config: filepath.Join(t.TempDir(), "config.toml")}
	w.smtpGate = newGate(t, "127.0.0.1:"+strconv.Itoa(smtpServer.Port()))
	w.imapGate = newGate(t, first.Addr())
	w.configure(t, compose, w.smtpGate.port)
	return w
}

func (w *writing) configure(t *testing.T, compose string, smtpPort int) {
	t.Helper()
	file := "version = 1\n"
	account := func(name, addr string, port int) {
		_, imapPort, _ := strings.Cut(addr, ":")
		file += "\n[[account]]\nname = " + strconv.Quote(name) + "\nemail = \"" + devimap.Username + "\"\nimap = { host = \"127.0.0.1\", port = " +
			imapPort + ", security = \"insecure\" }\npassword.command = [\"echo\", \"" + devimap.Password + "\"]\n"
		if port != 0 {
			file += "smtp = { host = \"127.0.0.1\", port = " + strconv.Itoa(port) + ", security = \"starttls\" }\n"
		}
	}
	account("dev", "127.0.0.1:"+strconv.Itoa(w.imapGate.port), smtpPort)
	account("second", w.imap2.Addr(), smtpPort)
	account("receive", w.imap.Addr(), 0)
	file += "\n[compose]\n" + compose + "\n"
	if err := os.WriteFile(w.config, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
}

// start creates a block, as a plugin that has just started does. The editor's
// terminal is a process of the test.
func (w *writing) start(t *testing.T) *writing {
	t.Helper()
	w.shared = &connections{}
	w.shared.outbox.log = log.New(io.Discard, "", 0)
	w.shared.outbox.retry = 100 * time.Millisecond
	// A slow machine makes many attempts while the server is away, and the
	// wait must not outgrow what a test waits for.
	w.shared.outbox.longest = 400 * time.Millisecond
	w.shared.outbox.tls = func() *tls.Config { return w.smtp.ClientTLS() }
	w.shared.outbox.launch = func(_ string, argv []string) error {
		cmd := exec.Command(argv[0], argv[1:]...)
		// The PATH that Rex starts programs with, and then this one, for a
		// build sandbox has its tools elsewhere.
		cmd.Env = []string{"SHELL=/bin/sh", "HOME=" + w.home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin:" + os.Getenv("PATH"),
			"VISUAL=" + os.Getenv("VISUAL"), "EDITOR=" + os.Getenv("EDITOR")}
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait()
		return nil
	}
	// Nothing is to write to the state directory while it is removed.
	shared := w.shared
	t.Cleanup(shared.outbox.close)
	w.testApp = w.block("block:test", "")
	w.await(t, "Build failed on main")
	return w
}

// block creates a block with an ID and options.
func (w *writing) block(id, options string) testApp {
	posted := make(chan func(), 256)
	settings, _ := json.Marshal(map[string]string{"config": w.config})
	mail := newMailBackend(w.shared, settings, json.RawMessage(options))
	info := rexplugin.BlockInfo{ID: id, StateDir: w.state, Post: func(f func()) { posted <- f }}
	a := testApp{app: newApp(info, mail, log.New(io.Discard, "", 0)), posted: posted}
	a.Resize(size)
	return a
}

// drafts is what the block has been told of the drafts.
func (a testApp) drafts() []ui.Outgoing { return a.model.Drafts() }

// one waits for there to be one draft, in a state.
func (a testApp) one(t *testing.T, state ui.OutgoingState) ui.Outgoing {
	t.Helper()
	a.until(t, "had one draft "+string(state), func() bool {
		return len(a.drafts()) == 1 && a.drafts()[0].State == state
	})
	return a.drafts()[0]
}

func (w *writing) files(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(w.state, "drafts", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestRepliesInAnEditorAndKeepsTheDraft(t *testing.T) {
	w := writer(t, "editor = "+appends("Looking into it."), devsmtp.Options{}).start(t)
	w.press("r")
	w.await(t, "Review · dev", "y send  e edit  s save draft")
	draft := w.one(t, ui.OutgoingReview)
	if !slices.Equal(draft.To, []mail.Address{{Name: "CI", Email: "ci@example.org"}}) || draft.Subject != "Re: Build failed on main" || draft.Account != "dev" ||
		!strings.Contains(strings.Join(draft.Preview, "\n"), "Looking into it.") {
		t.Errorf("draft %+v", draft)
	}
	for _, file := range w.files(t) {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		dir, _ := os.Stat(filepath.Dir(file))
		if info.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
			t.Errorf("%s has mode %v in a directory of mode %v", file, info.Mode(), dir.Mode())
		}
	}
	if n := len(w.smtp.Messages()); n != 0 {
		t.Errorf("%d messages were sent", n)
	}
}

func TestDiscardsADraftThatWasNotChanged(t *testing.T) {
	w := writer(t, `editor = ["true"]`, devsmtp.Options{}).start(t)
	w.press("c")
	w.await(t, "not changed, so it is discarded")
	if len(w.drafts()) != 0 || len(w.files(t)) != 0 {
		t.Errorf("drafts %v, files %v", w.drafts(), w.files(t))
	}
}

// The editor is found where the login shell has it, which the PATH that Rex
// starts programs with does not say.
func TestFindsTheEditorOnTheLoginShellsPath(t *testing.T) {
	for name, c := range map[string]struct{ compose, profile string }{
		"EDITOR":     {"", "EDITOR='my-editor from-EDITOR'; export EDITOR"},
		"VISUAL":     {"", "EDITOR=false; VISUAL='my-editor from-VISUAL'; export EDITOR VISUAL"},
		"the config": {`editor = ["my-editor", "from-config"]`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("VISUAL", "")
			t.Setenv("EDITOR", "")
			tools := filepath.Join(t.TempDir(), "my tools")
			if err := os.MkdirAll(tools, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tools, "my-editor"), []byte("#!/bin/sh\necho \"$1\" >>\"$2\"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			w := writer(t, c.compose, devsmtp.Options{})
			profile := "PATH='" + tools + "':$PATH; export PATH\necho noise\n" + c.profile + "\n"
			if err := os.WriteFile(filepath.Join(w.home, ".profile"), []byte(profile), 0o600); err != nil {
				t.Fatal(err)
			}
			w.start(t).press("c")
			want := map[string]string{"EDITOR": "from-EDITOR", "VISUAL": "from-VISUAL", "the config": "from-config"}[name]
			w.await(t, "Review · dev", want)
		})
	}
}

func TestOpensNothingForAnAccountThatCannotSend(t *testing.T) {
	w := writer(t, `editor = ["false"]`, devsmtp.Options{}).start(t)
	w.press("]]")
	w.await(t, "receive", "Build failed on main")
	for _, key := range []string{"c", "r", "R", "F"} {
		w.press(key)
		w.await(t, `Account "receive" cannot send`)
		w.press("j")
	}
	if len(w.files(t)) != 0 {
		t.Errorf("files %v", w.files(t))
	}
}

// The draft outlives the plugin, with its editor still open or gone.
func TestOffersADraftAgainAfterARestart(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	up := gate + ".up"
	w := writer(t, `editor = ["/bin/sh", "-c", "touch '`+up+`'; while [ ! -e '`+gate+`' ]; do sleep 0.05; done; echo after >>\"$0\""]`, devsmtp.Options{}).start(t)
	// The first plugin holds its end of the pipe until it dies. Two readers in
	// one test process would not be that: one of them alone would be woken.
	died := make(chan struct{})
	gone := make(chan struct{})
	w.shared.outbox.await = func(pipe string, _ bool) error {
		defer close(gone)
		fd, err := syscall.Open(pipe, syscall.O_RDONLY, 0)
		for errors.Is(err, syscall.EINTR) {
			fd, err = syscall.Open(pipe, syscall.O_RDONLY, 0)
		}
		if err != nil {
			return err
		}
		<-died
		return errors.Join(syscall.Close(fd), errClosed)
	}
	w.press("r")
	w.until(t, "the editor to start", func() bool { _, err := os.Stat(up); return err == nil })
	w.Close()
	w.shared.outbox.close()
	close(died)
	<-gone
	w.start(t)
	w.one(t, ui.OutgoingEditing)
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	draft := w.one(t, ui.OutgoingReview)
	if !strings.Contains(strings.Join(draft.Preview, "\n"), "after") {
		t.Errorf("draft %+v", draft)
	}
	w.restart(t)
	w.await(t, "Review · dev", "after")
}

func TestReviewsADraftAndSendsNothingByItself(t *testing.T) {
	w := writer(t, "editor = "+appends("Looking into it."), devsmtp.Options{}).start(t)
	w.press("r")
	w.await(t, "Review · dev", "From:    dev@example.org", "To (1)   ci@example.org  CI",
		"Subject: Re: Build failed on main", "> The build of main failed in the test step.", "Looking into it.")

	// Enter and the keys of the mail do nothing to it.
	w.press("\rjsm")
	w.one(t, ui.OutgoingReview)
	w.press("q")
	w.one(t, ui.OutgoingReview)
	if n := len(w.smtp.Messages()); n != 0 {
		t.Errorf("%d messages were sent", n)
	}
}

func TestDiscardsAReviewedDraftOnASecondD(t *testing.T) {
	w := writer(t, "editor = "+appends("x"), devsmtp.Options{}).start(t)
	w.press("r")
	w.await(t, "Review · dev")
	w.press("d")
	w.await(t, "Press d again")
	w.press("j")
	w.press("d")
	w.one(t, ui.OutgoingReview)
	w.press("d")
	w.until(t, "discarded", func() bool { return len(w.drafts()) == 0 })
	if len(w.files(t)) != 0 {
		t.Errorf("files %v", w.files(t))
	}
}

func TestShowsWhereADraftIsWrong(t *testing.T) {
	w := writer(t, `editor = ["/bin/sh", "-c", "printf 'From: dev@example.org\\nTo: nobody\\n\\nhi\\n' >\"$0\""]`, devsmtp.Options{}).start(t)
	w.press("c")
	w.await(t, "Review · dev", "! line 2: To:")
}

func loadAccounts(t *testing.T, path string) []config.Account {
	t.Helper()
	accounts, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return accounts
}

// The editor's end is known by its pipe closing, so the pipe has to stay open
// for as long as the editor runs.
func TestAWaitingEditorIsNotTakenForDone(t *testing.T) {
	w := writer(t, `editor = ["/bin/sh", "-c", "sleep 1; echo late >>\"$0\""]`, devsmtp.Options{}).start(t)
	w.press("r")
	w.await(t, "Review · dev", "late")
}

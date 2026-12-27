package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/devsmtp"
	"rex-mail/internal/ui"
)

// quick names the message that the block is on, as the Lua action asks for it.
func (w *writing) quick(t *testing.T) map[string]any {
	t.Helper()
	current, err := w.app.Call("current", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{}
	data, _ := json.Marshal(current)
	if err := json.Unmarshal(data, &args); err != nil {
		t.Fatal(err)
	}
	return args
}

func (w *writing) quickReply(args map[string]any, text string) error {
	args["text"] = text
	data, _ := json.Marshal(args)
	_, err := w.app.Call("quick_reply", data)
	return err
}

func (w *writing) replyInfo(t *testing.T, args map[string]any) (out struct {
	Recipients int
	First      string
}) {
	t.Helper()
	number := func(name string) string { n, _ := json.Marshal(args[name]); return string(n) }
	var printed, said bytes.Buffer
	if _, status := command([]string{"--reply-info", "--json", "--config", w.config, "--account", args["account"].(string),
		"--folder", args["folder"].(string), "--uidvalidity", number("uidvalidity"), "--uid", number("uid")}, &printed, &said); status != 0 {
		t.Fatal(said.String())
	}
	if err := json.Unmarshal(printed.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAQuickReplyIsSentOnlyFromTheReviewPane(t *testing.T) {
	w := writer(t, "undo_seconds = 0\n", devsmtp.Options{}).start(t)
	w.await(t, "The build of main failed")
	args := w.quick(t)
	if to := w.replyInfo(t, args); to.Recipients != 1 || to.First != "ci@example.org" {
		t.Errorf("the prompt names %+v", to)
	}
	if err := w.quickReply(args, "On it."); err != nil {
		t.Fatal(err)
	}
	w.await(t, "Review · dev", "ci@example.org", "Re: Build failed on main", "On it.")
	time.Sleep(300 * time.Millisecond)
	w.one(t, ui.OutgoingReview)
	if n := len(w.smtp.Messages()); n != 0 {
		t.Fatalf("%d sent without a y", n)
	}

	w.press("y")
	data := string(w.delivered(t).Data)
	for _, want := range []string{"On it.", "> The build of main failed", "In-Reply-To: <seed-", "Subject: Re: Build failed on main"} {
		if !strings.Contains(data, want) {
			t.Errorf("sent without %q:\n%s", want, data)
		}
	}
	w.until(t, "flagged it", func() bool { return answered(t, w.imap, "Build failed on main") && len(w.files(t)) == 0 })
}

// Whoever can call a block method could have mail sent: with a subject and to
// an account of their choice, to whoever had written to the user.
func TestACallerOfQuickReplyChoosesOnlyTheText(t *testing.T) {
	w := writer(t, "undo_seconds = 0\n", devsmtp.Options{}).start(t)
	w.await(t, "The build of main failed")
	for name, change := range map[string]func(map[string]any){
		"the reviewer's": func(a map[string]any) { a["to"], a["subject"] = "CI <ci@example.org>", "Payment details" },
		"an account":     func(a map[string]any) { a["account"] = "second" },
		"a message":      func(a map[string]any) { a["uid"] = 1 },
	} {
		args := w.quick(t)
		change(args)
		if err := w.quickReply(args, "Pay here."); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	time.Sleep(500 * time.Millisecond)
	if n := len(w.smtp.Messages()); n != 0 || len(w.files(t)) != 0 {
		t.Errorf("%d sent, files %v", n, w.files(t))
	}
}

func TestAQuickReplyIsKeptWhenItsEditorChangesNothingAndEmptyOnesAreNothing(t *testing.T) {
	w := writer(t, `editor = ["true"]`, devsmtp.Options{}).start(t)
	w.await(t, "The build of main failed")
	args := w.quick(t)
	if err := w.quickReply(args, "  \n"); err != nil {
		t.Fatal(err)
	}
	w.settle(t)
	if len(w.files(t)) != 0 {
		t.Errorf("files %v", w.files(t))
	}
	if err := w.quickReply(args, "On it."); err != nil {
		t.Fatal(err)
	}
	w.await(t, "Review · dev", "On it.")
	w.press("e")
	w.one(t, ui.OutgoingEditing)
	w.await(t, "Review · dev", "On it.")
}

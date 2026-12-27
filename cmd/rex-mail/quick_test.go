package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"rex-mail/internal/devsmtp"
	"rex-mail/internal/ui"
)

// quick asks the block what it is on and whom a reply would go to, as the Lua
// action does, and returns the arguments of quick_reply without the text.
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
	var out, said bytes.Buffer
	folder, _ := args["folder"].(string)
	number := func(name string) string { n, _ := json.Marshal(args[name]); return string(n) }
	if _, status := command([]string{"--reply-info", "--json", "--config", w.config, "--account", args["account"].(string),
		"--folder", folder, "--uidvalidity", number("uidvalidity"), "--uid", number("uid")}, &out, &said); status != 0 {
		t.Fatal(said.String())
	}
	if err := json.Unmarshal(out.Bytes(), &args); err != nil {
		t.Fatal(err)
	}
	return args
}

func (w *writing) quickReply(t *testing.T, args map[string]any, text string) {
	t.Helper()
	args["text"] = text
	data, _ := json.Marshal(args)
	w.call(t, "quick_reply", string(data))
}

func TestSendsAQuickReply(t *testing.T) {
	w := writer(t, "undo_seconds = 0\n", devsmtp.Options{}).start(t)
	w.await(t, "The build of main failed")
	args := w.quick(t)
	if args["to"] != "CI <ci@example.org>" || args["subject"] != "Re: Build failed on main" {
		t.Fatalf("asked %v", args)
	}
	w.quickReply(t, args, "On it.")
	data := string(w.delivered(t).Data)
	for _, want := range []string{"On it.", "> The build of main failed", "In-Reply-To: <seed-", "Subject: Re: Build failed on main"} {
		if !strings.Contains(data, want) {
			t.Errorf("sent without %q:\n%s", want, data)
		}
	}
	w.until(t, "flagged it", func() bool { return answered(t, w.imap, "Build failed on main") && len(w.files(t)) == 0 })
}

func TestAQuickReplyCanBeTakenBackAndEmptyOnesAreNothing(t *testing.T) {
	w := writer(t, "undo_seconds = 30\n", devsmtp.Options{}).start(t)
	w.await(t, "The build of main failed")
	args := w.quick(t)
	w.quickReply(t, args, "  \n")
	if len(w.files(t)) != 0 {
		t.Errorf("files %v", w.files(t))
	}
	w.quickReply(t, args, "On it.")
	w.await(t, "Sending in", "to CI <ci@example.org>")
	w.press("z")
	w.await(t, "Review · dev", "On it.")
	if n := len(w.smtp.Messages()); n != 0 || w.drafts()[0].State != ui.OutgoingReview {
		t.Errorf("%d sent, %+v", n, w.drafts())
	}
}

func TestAQuickReplyWaitsWhileOffline(t *testing.T) {
	w := writer(t, "undo_seconds = 0\n", devsmtp.Options{}).start(t)
	w.await(t, "The build of main failed")
	args := w.quick(t)
	w.imapGate.shut(true)
	w.quickReply(t, args, "On it.")
	w.await(t, "Outbox 1")
	w.imapGate.shut(false)
	w.sentOnce(t)
	if data := string(w.smtp.Messages()[0].Data); !strings.Contains(data, "> The build of main failed") {
		t.Errorf("sent:\n%s", data)
	}
}

func TestAQuickReplyGoesToWhomThePromptNamedOrNotAtAll(t *testing.T) {
	w := writer(t, "undo_seconds = 0\n", devsmtp.Options{}).start(t)
	w.await(t, "The build of main failed")
	args := w.quick(t)
	args["to"] = "Someone <else@example.org>"
	w.quickReply(t, args, "On it.")
	w.await(t, "Review · dev", "not go to whom the prompt named")
	if n := len(w.smtp.Messages()); n != 0 {
		t.Errorf("%d sent", n)
	}
}

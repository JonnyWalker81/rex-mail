package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"rex-mail/internal/compose"
	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/ui"
)

// A quick reply is typed at a prompt and takes no editor. The block then shows
// it for review, as it does any other draft.

// promptWidth is the room that the prompt's title has for an address.
const promptWidth = 40

// replyInfo prints whom a quick reply to a message would go to, for the prompt.
func replyInfo(w io.Writer, path, name string, id mail.MessageID, asJSON bool) error {
	if path == "" {
		var err error
		if path, err = config.DefaultPath(); err != nil {
			return err
		}
	}
	accounts, err := config.Load(path)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(accounts, func(a config.Account) bool { return a.Name == name })
	switch {
	case i < 0:
		return fmt.Errorf("there is no account %q", name)
	case accounts[i].SMTP == nil:
		return fmt.Errorf("account %q cannot send: it has no smtp settings in %s", name, path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	conn := (&connections{}).to(path, accounts, i)
	defer conn.backend.Close()
	message, err := conn.backend.Fetch(ctx, id) // marks nothing read
	if err != nil {
		return err
	}
	original, err := compose.ParseOriginal(ctx, id, message.Raw)
	if err != nil {
		return err
	}
	recipients := compose.Reply(original, accounts[i].From, accounts[i].Own()).Envelope().Recipients()
	if original.UnusableSender || len(recipients) == 0 {
		return errors.New("the sender's address cannot be used; answer with r and check who it goes to")
	}
	out := struct {
		Recipients int    `json:"recipients"`
		First      string `json:"first"`
	}{len(recipients), ui.ShortAddress(recipients[0], promptWidth)}
	if asJSON {
		return json.NewEncoder(w).Encode(out)
	}
	_, err = fmt.Fprintf(w, "%d\t%s\n", out.Recipients, out.First)
	return err
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

const (
	unreadLimit   = 100
	unreadTimeout = time.Minute
)

// unreadMessage is one line of --list-unread. Account, Folder, UIDValidity and
// UID are what the block option "message" takes to name it.
type unreadMessage struct {
	Account     string    `json:"account"`
	Folder      string    `json:"folder"`
	UIDValidity uint32    `json:"uidvalidity"`
	UID         uint32    `json:"uid"`
	From        string    `json:"from"`
	Subject     string    `json:"subject"`
	Date        time.Time `json:"date"`
	Shown       string    `json:"shown"` // the date as the message list has it
}

// listUnread prints the newest unread messages of the inboxes of every enabled
// account. An account that cannot be read is named on stderr and left out, and
// it is an error when none can be.
func listUnread(stdout, stderr io.Writer, path string, limit int, asJSON bool) error {
	if limit < 1 {
		return fmt.Errorf("--limit %d is not a positive number", limit)
	}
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
	ctx, cancel := context.WithTimeout(context.Background(), unreadTimeout)
	defer cancel()

	shared := &connections{}
	found := make([][]unreadMessage, len(accounts))
	failed := make([]error, len(accounts))
	var reading sync.WaitGroup
	for i := range accounts {
		conn := shared.to(path, accounts, i)
		reading.Go(func() {
			defer conn.backend.Close()
			found[i], failed[i] = unreadOf(ctx, conn.backend, accounts[i].Name, limit)
		})
	}
	reading.Wait()

	out := []unreadMessage{}
	for i, messages := range found {
		if failed[i] != nil {
			fmt.Fprintf(stderr, "rex-mail: account %q: %s\n", accounts[i].Name, term.Clean(failed[i].Error(), ' '))
		}
		out = append(out, messages...)
	}
	if !slices.Contains(failed, nil) {
		return errors.New("no account could be read")
	}
	slices.SortStableFunc(out, func(a, b unreadMessage) int { return b.Date.Compare(a.Date) })
	out = out[:min(len(out), limit)]
	if asJSON {
		return json.NewEncoder(stdout).Encode(out)
	}
	for _, m := range out {
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\n", m.Account, m.Shown, m.From, m.Subject)
	}
	return nil
}

// unreadOf is the newest unread messages of one account's inbox. Listing them
// marks none read.
func unreadOf(ctx context.Context, backend mail.Backend, account string, limit int) ([]unreadMessage, error) {
	const folder = "INBOX"
	summaries, _, err := backend.Search(ctx, folder, mail.Query{Unread: true}, mail.Page{Limit: limit})
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var out []unreadMessage
	for i, row := range rows(0, summaries, now) {
		out = append(out, unreadMessage{
			Account: term.Clean(account, ' '), Folder: folder, UIDValidity: row.UIDValidity, UID: row.UID,
			From: term.Clean(row.From, ' '), Subject: term.Clean(row.Subject, ' '),
			Date: summaries[i].Date, Shown: shownDate(summaries[i].Date, now),
		})
	}
	return out, nil
}

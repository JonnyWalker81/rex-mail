// Command rex-mail-check signs in to the configured accounts and prints their
// folders and newest inbox subjects. It changes nothing on the server.
//
// --search 'from:ada is:unread invoice' prints the inbox messages that match
// instead, and --watch then reports changes to the inbox until interrupted.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"text/tabwriter"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
)

func main() {
	path := flag.String("config", "", "accounts file (default $XDG_CONFIG_HOME/rex-mail/accounts.toml)")
	name := flag.String("account", "", "check only the account with this name")
	search := flag.String("search", "", "print the newest inbox messages that match this query")
	watch := flag.Bool("watch", false, "report changes to one account's inbox until interrupted")
	flag.Parse()
	if err := run(*path, *name, *search, *watch); err != nil {
		fmt.Fprintln(os.Stderr, "rex-mail-check:", err)
		os.Exit(1)
	}
}

func run(path, only, search string, watch bool) error {
	query, err := mail.ParseQuery(search)
	if err != nil {
		return fmt.Errorf("--search: %w", err)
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
	if only != "" {
		accounts = slices.DeleteFunc(accounts, func(a config.Account) bool { return a.Name != only })
		if len(accounts) == 0 {
			return fmt.Errorf("%s has no account %q", path, only)
		}
	}
	if watch && len(accounts) > 1 {
		return errors.New("--watch follows one account; name it with -account")
	}
	var failures []error
	for _, account := range accounts {
		backend := imap.New(account, nil)
		err := check(backend, account, search != "", query)
		if err == nil && watch {
			err = follow(backend)
		}
		backend.Close()
		if err != nil {
			failures = append(failures, fmt.Errorf("account %q: %w", account.Name, err))
		}
	}
	return errors.Join(failures...)
}

func check(backend mail.Backend, account config.Account, search bool, query mail.Query) error {
	// Long enough to answer a keychain or pinentry prompt.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	fmt.Printf("%s: %s at %s\n\n", account.Name, account.Username, account.Addr())
	folders, err := backend.Folders(ctx)
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "FOLDER\tROLE\tUNREAD\tTOTAL")
	for _, f := range folders {
		fmt.Fprintf(table, "%q\t%s\t%d\t%d\n", f.Name, f.Role, f.Unread, f.Total)
	}
	if err := table.Flush(); err != nil {
		return err
	}

	page := mail.Page{Limit: 10}
	var newest []mail.Summary
	if search {
		var total int
		if newest, total, err = backend.Search(ctx, "INBOX", query, page); err == nil {
			fmt.Printf("\nMatches in INBOX: %d, newest first\n", total)
		}
	} else if newest, _, err = backend.List(ctx, "INBOX", page); err == nil {
		fmt.Println("\nNewest in INBOX:")
	}
	if err != nil {
		return err
	}
	for _, m := range newest {
		fmt.Printf("  %s  %s\n", m.Date.Local().Format("2006-01-02 15:04"), m.Subject)
	}
	return nil
}

// follow prints the changes to the inbox until Ctrl+C.
func follow(backend mail.Backend) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	events, err := backend.Watch(ctx, "INBOX")
	if err != nil {
		return err
	}
	fmt.Println("\nWatching INBOX. Ctrl+C stops.")
	for event := range events {
		now := time.Now().Format("15:04:05")
		switch e := event.(type) {
		case mail.Arrived:
			fmt.Printf("%s  %d arrived\n", now, e.Count)
		case mail.Expunged:
			fmt.Printf("%s  messages removed\n", now)
		case mail.FlagsChanged:
			fmt.Printf("%s  message %d is now %s\n", now, e.ID.UID, flagWords(e.Flags))
		case mail.Lost:
			fmt.Printf("%s  connection lost, reconnecting\n", now)
		case mail.Reset:
			fmt.Printf("%s  list the folder again\n", now)
		case mail.Ended:
			return e.Err
		}
	}
	return nil
}

func flagWords(flags mail.Flags) string {
	seen, star := "unread", ""
	if flags.Has(mail.Seen) {
		seen = "read"
	}
	if flags.Has(mail.Flagged) {
		star = ", flagged"
	}
	if flags.Has(mail.Deleted) {
		star += ", deleted"
	}
	return seen + star
}

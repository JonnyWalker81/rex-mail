package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
	"rex-mail/internal/mail/smtp"
)

// checkCommand signs in to the configured accounts, over IMAP and over SMTP where
// there is an smtp table, and prints their folders and newest inbox subjects. It
// sends nothing and changes nothing on the server.
//
// --search 'from:ada is:unread invoice' prints the inbox messages that match
// instead, and --watch then reports changes to the inbox until interrupted.
func checkCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "check", Short: "Sign in to the accounts and print their folders and newest messages", Args: flagsOnly}
	flags := cmd.Flags()
	path := flags.String("config", "", "config file (default $XDG_CONFIG_HOME/rex-mail/config.toml)")
	only := flags.String("account", "", "check only the account with this name")
	search := flags.String("search", "", "print the newest inbox messages that match this query")
	watch := flags.Bool("watch", false, "report changes to one account's inbox until interrupted")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return checkAccounts(cmd.OutOrStdout(), *path, *only, *search, *watch)
	}
	return cmd
}

func checkAccounts(stdout io.Writer, path, only, search string, watch bool) error {
	query, err := mail.ParseQuery(search)
	if err != nil {
		return fmt.Errorf("--search: %w", err)
	}
	if path, err = configPath(path); err != nil {
		return err
	}
	accounts, err := config.Load(path)
	if err != nil {
		return err
	}
	if only != "" {
		accounts = slices.DeleteFunc(accounts, func(a config.Account) bool { return a.Name != only })
		if len(accounts) == 0 {
			return fmt.Errorf("%s has no enabled account %q", path, only)
		}
	}
	if watch && len(accounts) > 1 {
		return errors.New("--watch follows one account; name it with --account")
	}
	var failures []error
	for _, account := range accounts {
		backend := imap.New(account, trust)
		err := check(stdout, backend, account, search != "", query)
		if account.SMTP != nil {
			err = errors.Join(err, checkSMTP(stdout, account))
		}
		if err == nil && watch {
			err = follow(stdout, backend)
		}
		backend.Close()
		if err != nil {
			failures = append(failures, fmt.Errorf("account %q: %w", account.Name, err))
		}
	}
	return errors.Join(failures...)
}

func check(stdout io.Writer, backend mail.Backend, account config.Account, search bool, query mail.Query) error {
	// Long enough to answer a keychain or pinentry prompt.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	fmt.Fprintf(stdout, "%s: %s at %s\n\n", account.Name, account.Username, account.Addr())
	folders, err := backend.Folders(ctx)
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "FOLDER\tROLE\tUNREAD\tTOTAL")
	for _, f := range folders {
		fmt.Fprintf(table, "%q\t%s\t%d\t%d\n", cmp.Or(f.Alias, f.Name), f.Role, f.Unread, f.Total)
	}
	if err := table.Flush(); err != nil {
		return err
	}

	page := mail.Page{Limit: 10}
	var newest []mail.Summary
	if search {
		var total int
		if newest, total, err = backend.Search(ctx, "INBOX", query, page); err == nil {
			fmt.Fprintf(stdout, "\nMatches in INBOX: %d, newest first\n", total)
		}
	} else if newest, _, err = backend.List(ctx, "INBOX", page); err == nil {
		fmt.Fprintln(stdout, "\nNewest in INBOX:")
	}
	if err != nil {
		return err
	}
	for _, m := range newest {
		fmt.Fprintf(stdout, "  %s  %s\n", m.Date.Local().Format("2006-01-02 15:04"), m.Subject)
	}
	return nil
}

// checkSMTP signs in to where the account sends mail, and sends nothing.
func checkSMTP(stdout io.Writer, account config.Account) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := smtp.Check(ctx, account, trust); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\nSMTP: signed in to %s as %s. Nothing was sent.\n", account.SMTP.Addr(), account.SMTP.Username)
	return nil
}

// follow prints the changes to the inbox until Ctrl+C.
func follow(stdout io.Writer, backend mail.Backend) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	events, err := backend.Watch(ctx, "INBOX")
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "\nWatching INBOX. Ctrl+C stops.")
	for event := range events {
		now := time.Now().Format("15:04:05")
		switch e := event.(type) {
		case mail.Arrived:
			fmt.Fprintf(stdout, "%s  %d arrived\n", now, e.Count)
		case mail.Expunged:
			fmt.Fprintf(stdout, "%s  messages removed\n", now)
		case mail.FlagsChanged:
			fmt.Fprintf(stdout, "%s  message %d is now %s\n", now, e.ID.UID, flagWords(e.Flags))
		case mail.Lost:
			fmt.Fprintf(stdout, "%s  connection lost, reconnecting\n", now)
		case mail.Reset:
			fmt.Fprintf(stdout, "%s  list the folder again\n", now)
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

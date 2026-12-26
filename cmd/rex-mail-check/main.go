// Command rex-mail-check signs in to the configured accounts and prints their
// folders and newest inbox subjects. It changes nothing on the server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
)

func main() {
	path := flag.String("config", "", "accounts file (default $XDG_CONFIG_HOME/rex-mail/accounts.toml)")
	name := flag.String("account", "", "check only the account with this name")
	flag.Parse()
	if err := run(*path, *name); err != nil {
		fmt.Fprintln(os.Stderr, "rex-mail-check:", err)
		os.Exit(1)
	}
}

func run(path, only string) error {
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
	var failures []error
	found := false
	for _, account := range accounts {
		if only != "" && account.Name != only {
			continue
		}
		found = true
		if err := check(account); err != nil {
			failures = append(failures, fmt.Errorf("account %q: %w", account.Name, err))
		}
	}
	if !found {
		return fmt.Errorf("%s has no account %q", path, only)
	}
	return errors.Join(failures...)
}

func check(account config.Account) error {
	// Long enough to answer a keychain or pinentry prompt.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	backend := imap.New(account, nil)
	defer backend.Close()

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

	newest, _, err := backend.List(ctx, "INBOX", mail.Page{Limit: 10})
	if err != nil {
		return err
	}
	fmt.Println("\nNewest in INBOX:")
	for _, m := range newest {
		fmt.Printf("  %s  %s\n", m.Date.Local().Format("2006-01-02 15:04"), m.Subject)
	}
	return nil
}

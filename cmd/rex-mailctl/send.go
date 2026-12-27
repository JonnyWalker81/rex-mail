package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"rex-mail/internal/compose"
	"rex-mail/internal/config"
	"rex-mail/internal/mail/imap"
	"rex-mail/internal/mail/smtp"
	"rex-mail/internal/send"
)

// noLimit is no cap on attachments but one that reading does not overflow.
const noLimit = math.MaxInt64 - 1

// sendCommand sends the draft in a file, in the editable form of compose. It
// sends only with --yes.
func sendCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "send", Short: "Send the draft in a file", Args: flagsOnly}
	flags := cmd.Flags()
	path := flags.String("config", "", "config file (default $XDG_CONFIG_HOME/rex-mail/config.toml)")
	name := flags.String("account", "", "the account to send from")
	draftPath := flags.String("draft", "", "file that holds the draft")
	dryRun := flags.Bool("dry-run", false, "print the recipients and the message, and send nothing")
	yes := flags.Bool("yes", false, "send to the recipients that are printed")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return sendDraft(cmd.OutOrStdout(), *path, *name, *draftPath, *dryRun, *yes)
	}
	return cmd
}

func sendDraft(stdout io.Writer, path, name, draftPath string, dryRun, yes bool) error {
	if name == "" || draftPath == "" {
		return errors.New("send wants --account and --draft")
	}
	var err error
	if path, err = configPath(path); err != nil {
		return err
	}
	accounts, err := config.Load(path)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(accounts, func(a config.Account) bool { return a.Name == name })
	if i < 0 {
		return fmt.Errorf("%s has no enabled account %q", path, name)
	}
	account := accounts[i]
	if account.SMTP == nil {
		return fmt.Errorf("account %q: %w", account.Name, smtp.ErrNoServer)
	}
	text, err := os.ReadFile(draftPath)
	if err != nil {
		return err
	}
	draft, err := compose.ParseText(string(text))
	if err != nil {
		return fmt.Errorf("%s: %w", draftPath, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	mailbox := imap.New(account, trust)
	defer mailbox.Close()
	message, err := send.Prepare(ctx, mailbox, account.Name, draft, noLimit, time.Now())
	if err != nil {
		return fmt.Errorf("%s: %w", draftPath, err)
	}

	recipients := message.Envelope.Recipients()
	fmt.Fprintf(stdout, "From: %s\nRecipients (%d):\n", message.Envelope.From.Email, len(recipients))
	for _, to := range recipients {
		fmt.Fprintf(stdout, "  %s\n", to)
	}
	if dryRun {
		fmt.Fprintf(stdout, "\n%s\nNothing was sent.\n", strings.ReplaceAll(string(message.Raw), "\r\n", "\n"))
		return nil
	}
	if !yes {
		return errors.New("nothing was sent; add --yes to send to these recipients, or --dry-run to see the message")
	}
	folder, err := send.Deliver(ctx, account, mailbox, trust, message)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "\nSent.")
	if folder == "" {
		fmt.Fprintln(stdout, "The server keeps its own copy.")
	} else {
		fmt.Fprintf(stdout, "A copy is in %q.\n", folder)
	}
	return nil
}

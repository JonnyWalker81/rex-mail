package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"rex-mail/internal/cli"
	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

const unstarted = `rex-mail is a block plugin that Rex starts itself. Declare it in init.lua and
open its "dev.rexmail.inbox" block; the README shows how. Flags: --version, --list-accounts, --list-unread,
--reply-info.`

// command carries out what the flags in args ask for. Without one it returns
// false, to run as the plugin.
func command(args []string, stdout, stderr io.Writer) (done bool, status int) {
	// Cobra shows how to call only what can be run.
	cmd := &cobra.Command{Use: "rex-mail", Run: func(*cobra.Command, []string) {}}
	flags := cmd.Flags()
	showVersion := flags.Bool("version", false, "print the version")
	list := flags.Bool("list-accounts", false, "print the names and addresses of the accounts")
	unread := flags.Bool("list-unread", false, "print the unread messages of every account's inbox, newest first")
	info := flags.Bool("reply-info", false, "print whom a reply to the message named by --account, --folder, --uidvalidity and --uid would go to")
	account := flags.String("account", "", "with --reply-info, the account's name")
	folder := flags.String("folder", "", "with --reply-info, the folder's name")
	validity := flags.Uint32("uidvalidity", 0, "with --reply-info, the folder's UIDVALIDITY")
	uid := flags.Uint32("uid", 0, "with --reply-info, the message's UID")
	limit := flags.Int("limit", unreadLimit, "with --list-unread, how many to print at most")
	asJSON := flags.Bool("json", false, "with --list-accounts or --list-unread, print JSON")
	path := flags.String("config", "", "with --list-accounts or --list-unread, the config file (default $XDG_CONFIG_HOME/rex-mail/config.toml)")

	err := cli.Parse(cmd, args, stderr)
	if errors.Is(err, cli.ErrHelp) {
		return true, 0
	}
	status = 1
	switch {
	case err != nil:
		status = 2
	case *showVersion:
		fmt.Fprintln(stdout, "rex-mail", version)
	case *list:
		err = listAccounts(stdout, *path, *asJSON)
	case *info:
		err = replyInfo(stdout, *path, *account, mail.MessageID{Folder: *folder, UIDValidity: *validity, UID: *uid}, *asJSON)
	case *unread:
		err = listUnread(stdout, stderr, *path, *limit, *asJSON)
	default:
		return false, 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "rex-mail:", term.Clean(err.Error(), ' '))
		return true, status
	}
	return true, 0
}

// listAccounts prints what tells the accounts apart, and nothing that signs in.
func listAccounts(w io.Writer, path string, asJSON bool) error {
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
	type listed struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	var out []listed
	for _, a := range accounts {
		out = append(out, listed{a.Name, a.Email})
	}
	if asJSON {
		return json.NewEncoder(w).Encode(out)
	}
	for _, a := range out {
		fmt.Fprintf(w, "%s\t%s\n", a.Name, a.Email)
	}
	return nil
}

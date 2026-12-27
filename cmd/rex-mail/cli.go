package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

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
	flags := flag.NewFlagSet("rex-mail", flag.ContinueOnError)
	flags.SetOutput(stderr)
	showVersion := flags.Bool("version", false, "print the version")
	list := flags.Bool("list-accounts", false, "print the names and addresses of the accounts")
	unread := flags.Bool("list-unread", false, "print the unread messages of every account's inbox, newest first")
	info := flags.Bool("reply-info", false, "print whom a reply to the message named by --account, --folder, --uidvalidity and --uid would go to")
	account := flags.String("account", "", "with --reply-info, the account's name")
	folder := flags.String("folder", "", "with --reply-info, the folder's name")
	validity := flags.Uint("uidvalidity", 0, "with --reply-info, the folder's UIDVALIDITY")
	uid := flags.Uint("uid", 0, "with --reply-info, the message's UID")
	limit := flags.Int("limit", unreadLimit, "with --list-unread, how many to print at most")
	asJSON := flags.Bool("json", false, "with --list-accounts or --list-unread, print JSON")
	path := flags.String("config", "", "with --list-accounts or --list-unread, the config file (default $XDG_CONFIG_HOME/rex-mail/config.toml)")
	switch err := flags.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return true, 0
	case err != nil:
		return true, 2
	case *showVersion:
		fmt.Fprintln(stdout, "rex-mail", version)
	case *list:
		if err := listAccounts(stdout, *path, *asJSON); err != nil {
			fmt.Fprintln(stderr, "rex-mail:", err)
			return true, 1
		}
	case *info:
		id := mail.MessageID{Folder: *folder, UIDValidity: uint32(*validity), UID: uint32(*uid)}
		if err := replyInfo(stdout, *path, *account, id, *asJSON); err != nil {
			fmt.Fprintln(stderr, "rex-mail:", term.Clean(err.Error(), ' '))
			return true, 1
		}
	case *unread:
		if err := listUnread(stdout, stderr, *path, *limit, *asJSON); err != nil {
			fmt.Fprintln(stderr, "rex-mail:", err)
			return true, 1
		}
	default:
		return false, 0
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

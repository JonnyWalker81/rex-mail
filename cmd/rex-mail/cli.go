package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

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
	// Only flags ask for something. Cobra would answer some words of its own.
	if len(args) == 0 || !strings.HasPrefix(args[0], "-") {
		return false, 0
	}
	done = true
	cmd := &cobra.Command{Use: "rex-mail", Args: cobra.ArbitraryArgs, SilenceErrors: true, SilenceUsage: true}
	flags := cmd.Flags()
	flags.SetInterspersed(false)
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

	cmd.RunE = func(*cobra.Command, []string) error {
		switch {
		case *showVersion:
			_, err := fmt.Fprintln(stdout, "rex-mail", version)
			return err
		case *list:
			return listAccounts(stdout, *path, *asJSON)
		case *info:
			return replyInfo(stdout, *path, *account, mail.MessageID{Folder: *folder, UIDValidity: *validity, UID: *uid}, *asJSON)
		case *unread:
			return listUnread(stdout, stderr, *path, *limit, *asJSON)
		}
		done = false
		return nil
	}
	cmd.SetArgs(args)
	cmd.SetOut(stderr) // help; what the flags ask for goes to stdout
	cmd.SetErr(stderr)
	wrong := false
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		wrong = true
		fmt.Fprint(stderr, cmd.UsageString())
		return err
	})
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(stderr, "rex-mail:", term.Clean(err.Error(), ' '))
		if wrong {
			return true, 2
		}
		return true, 1
	}
	return done, 0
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

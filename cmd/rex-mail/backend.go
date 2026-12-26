package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
	"rex-mail/internal/render"
	"rex-mail/internal/ui"
)

// commandTimeout bounds one command, including the sign-in that the first one
// makes. It leaves time to answer a keychain or pinentry prompt.
const commandTimeout = 2 * time.Minute

// connections holds one mail.Backend for each account that a block has shown,
// for the blocks to share.
type connections struct {
	mu   sync.Mutex
	open []connection
}

type connection struct {
	account config.Account
	backend mail.Backend
}

func (c *connections) to(account config.Account) mail.Backend {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, open := range c.open {
		// An account that the file now describes differently is another one.
		if reflect.DeepEqual(open.account, account) {
			return open.backend
		}
	}
	backend := imap.New(account, nil)
	c.open = append(c.open, connection{account, backend})
	return backend
}

// mailBackend is the mail of one block.
type mailBackend struct {
	shared *connections
	file   string // the config file
	name   string // of the account to show; "" is the first one
	// invalid is what was wrong with the plugin's settings or the block's
	// options.
	invalid *ui.SetupNeeded

	// LoadFolders sets these, and the UI asks for nothing else before it has
	// had folders.
	account config.Account
	server  mail.Backend
}

// newMailBackend reads which account a block is to show from the plugin's
// settings and the block's options.
func newMailBackend(shared *connections, settings, options json.RawMessage) *mailBackend {
	var set struct {
		Config string `json:"config"`
	}
	var opts struct {
		Account string `json:"account"`
	}
	b := &mailBackend{shared: shared}
	invalid := func(where, problem, fix string) *mailBackend {
		b.invalid = &ui.SetupNeeded{File: where, Problem: problem, Fix: fix}
		return b
	}
	const fixSettings = `In init.lua, use rex.plugin{ settings = { config = "/absolute/path/config.toml" } } and restart the plugin.`
	if err := decode(settings, &set); err != nil {
		return invalid("The plugin's settings", err.Error(), fixSettings)
	}
	if err := decode(options, &opts); err != nil {
		return invalid("The block's options", err.Error(), `The only option is "account", the name of an account.`)
	}
	b.file, b.name = set.Config, opts.Account
	switch {
	case b.file == "":
		path, err := config.DefaultPath()
		if err != nil {
			return invalid("The config file", err.Error(), fixSettings)
		}
		b.file = path
	case !filepath.IsAbs(b.file):
		return invalid("The plugin's settings", fmt.Sprintf("config is %q, which is not an absolute path.", b.file), fixSettings)
	}
	return b
}

// decode reads a JSON object that may be left out, and refuses keys that v has
// no field for.
func decode(data json.RawMessage, v any) error {
	if len(data) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(v)
}

func (b *mailBackend) run(cmd ui.Cmd) ui.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	switch cmd := cmd.(type) {
	case ui.LoadFolders:
		return b.loadFolders(ctx, cmd)
	case ui.LoadFolder:
		page := mail.Page{Offset: cmd.Offset, Limit: cmd.Limit}
		var summaries []mail.Summary
		var total int
		var err error
		switch source := cmd.Source.(type) {
		case nil:
			summaries, total, err = b.server.List(ctx, string(cmd.ID), page)
		case ui.Search:
			summaries, total, err = b.server.Search(ctx, string(cmd.ID), source.Query, page)
		}
		if err != nil {
			return b.failed(cmd, err)
		}
		return ui.FolderLoaded{Request: cmd, Rows: rows(summaries, time.Now()), Total: total}
	case ui.OpenMessage:
		message, err := b.server.Fetch(ctx, serverID(cmd.Folder, cmd.ID))
		if err != nil {
			return b.failed(cmd, err)
		}
		parsed, err := render.Parse(message.Raw)
		if err != nil {
			return b.failed(cmd, err)
		}
		return ui.MessageLoaded{Folder: cmd.Folder, ID: cmd.ID, Mail: parsed, Raw: message.Raw}
	case ui.SetFlag:
		add, remove := imapFlags[cmd.Flag], mail.Flags(0)
		if !cmd.On {
			add, remove = remove, add
		}
		if err := b.server.SetFlags(ctx, []mail.MessageID{serverID(cmd.Folder, cmd.ID)}, add, remove); err != nil {
			return b.failed(cmd, err)
		}
		return ui.Changed{Cmd: cmd}
	case ui.Move:
		if err := b.server.Move(ctx, []mail.MessageID{serverID(cmd.Folder, cmd.ID)}, string(cmd.Dest)); err != nil {
			return b.failed(cmd, err)
		}
		return ui.Changed{Cmd: cmd}
	}
	panic(fmt.Sprintf("no such command: %T", cmd))
}

// loadFolders reads the config file each time, so that a corrected one takes
// effect without a restart.
func (b *mailBackend) loadFolders(ctx context.Context, cmd ui.LoadFolders) ui.Msg {
	if b.invalid != nil {
		return *b.invalid
	}
	setup := func(problem, fix string) ui.Msg {
		return ui.SetupNeeded{File: b.file, Problem: problem, Fix: fix}
	}
	accounts, err := config.Load(b.file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return setup("The file does not exist.", "Run rex-mailctl import aerc, or write it as docs/config.md shows, then press r.")
	case err != nil:
		return setup(strings.TrimPrefix(err.Error(), b.file+": "), "Correct the file, then press r.")
	}
	i := 0
	if b.name != "" {
		i = slices.IndexFunc(accounts, func(a config.Account) bool { return a.Name == b.name })
		if i < 0 {
			return setup(fmt.Sprintf("It has no account named %q.", b.name),
				"Add the account and press r, or create a block with the name of one that is there.")
		}
	}
	b.account, b.server = accounts[i], b.shared.to(accounts[i])

	folders, err := b.server.Folders(ctx)
	if err != nil {
		return b.failed(cmd, err)
	}
	return ui.FoldersLoaded{Folders: uiFolders(folders)}
}

// failed words an error for the screen.
func (b *mailBackend) failed(cmd ui.Cmd, err error) ui.Failed {
	failed := ui.Failed{Cmd: cmd}
	switch {
	case errors.Is(err, mail.ErrAuth):
		failed.Text = fmt.Sprintf("Sign-in failed. Check the password of account %q in %s.\n(%v)", b.account.Name, b.file, err)
	case errors.Is(err, mail.ErrOffline):
		failed.Text = fmt.Sprintf("Cannot reach %s.\n(%v)", b.account.Addr(), err)
	case errors.Is(err, mail.ErrStale):
		failed.Text, failed.Stale = "The folder changed on the server, so it is listed again.", true
	case errors.Is(err, mail.ErrNotFound):
		failed.Text = "That folder or message is no longer on the server."
	case errors.Is(err, context.DeadlineExceeded):
		failed.Text = "The server took too long to answer."
	default:
		failed.Text = err.Error()
	}
	return failed
}

var imapFlags = map[ui.Flag]mail.Flags{ui.FlagRead: mail.Seen, ui.FlagStar: mail.Flagged}

var uiRoles = map[mail.Role]ui.Role{mail.RoleInbox: ui.RoleInbox, mail.RoleArchive: ui.RoleArchive, mail.RoleAll: ui.RoleAll, mail.RoleTrash: ui.RoleTrash}

// uiFolders is the folders as listed, with the inbox first.
func uiFolders(folders []mail.Folder) []ui.Folder {
	var out []ui.Folder
	for _, f := range folders {
		folder := ui.Folder{ID: ui.FolderID(f.Name), Name: cmp.Or(f.Alias, f.Name), Unread: f.Unread, Role: uiRoles[f.Role]}
		if f.Role == mail.RoleInbox {
			folder.Name = cmp.Or(f.Alias, "Inbox")
			out = slices.Insert(out, 0, folder)
			continue
		}
		out = append(out, folder)
	}
	return out
}

// A ui.MessageID is the UID and the UIDVALIDITY that it holds under.
const messageIDFormat = "%d:%d"

func uiID(id mail.MessageID) ui.MessageID {
	return ui.MessageID(fmt.Sprintf(messageIDFormat, id.UIDValidity, id.UID))
}

func serverID(folder ui.FolderID, id ui.MessageID) mail.MessageID {
	m := mail.MessageID{Folder: string(folder)}
	// uiID wrote the ID, so it scans.
	fmt.Sscanf(string(id), messageIDFormat, &m.UIDValidity, &m.UID)
	return m
}

func rows(summaries []mail.Summary, now time.Time) []ui.Row {
	var out []ui.Row
	for _, s := range summaries {
		row := ui.Row{
			ID:            uiID(s.ID),
			From:          "(no sender)",
			Subject:       s.Subject,
			Date:          shownDate(s.Date, now),
			Unread:        !s.Flags.Has(mail.Seen),
			Flagged:       s.Flags.Has(mail.Flagged),
			HasAttachment: s.HasAttachment,
		}
		if len(s.From) > 0 {
			row.From = s.From[0].Name
			if row.From == "" {
				row.From = s.From[0].Email
			}
		}
		if row.Subject == "" {
			row.Subject = "(no subject)"
		}
		out = append(out, row)
	}
	return out
}

// shownDate is the time of day for today's mail, and otherwise the day.
func shownDate(date, now time.Time) string {
	date = date.In(now.Location())
	switch {
	case date.Year() != now.Year():
		return date.Format("2006-01-02")
	case date.YearDay() != now.YearDay():
		return date.Format("Jan 2")
	}
	return date.Format("15:04")
}

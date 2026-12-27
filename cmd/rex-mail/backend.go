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
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/render"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// commandTimeout bounds one command, including the sign-in that the first one
// makes. It leaves time to answer a keychain or pinentry prompt.
const commandTimeout = 2 * time.Minute

// mailBackend is the mail of one block.
type mailBackend struct {
	shared *connections
	file   string // the config file
	name   string // of the account to show; "" is the first one
	// asked is the message that the block's options name, or nil.
	asked *ui.Place
	// invalid is what was wrong with the plugin's settings or the block's
	// options.
	invalid *ui.SetupNeeded

	// LoadFolders sets these, and the UI asks for nothing else before it has
	// had folders.
	conn   *connection
	epoch  epoch        // of the account that conn is to
	latest atomic.Int64 // epoch, for other goroutines

	waiting waiting
}

// newMailBackend reads which account a block is to show from the plugin's
// settings and the block's options.
func newMailBackend(shared *connections, settings, options json.RawMessage) *mailBackend {
	var set struct {
		Config string `json:"config"`
	}
	var opts struct {
		Account string     `json:"account"`
		Message *ui.Place  `json:"message"`
		View    ui.Showing `json:"view"`
		Only    bool       `json:"only"`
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
		return invalid("The block's options", err.Error(), `The options are "account", "message", "view" and "only".`)
	}
	b.file, b.name = set.Config, opts.Account
	if opts.Message != nil {
		opts.Message.View = cmp.Or(opts.View, ui.ViewReader)
		opts.Message.Only = opts.Only
		b.asked = opts.Message
	}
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

func (b *mailBackend) message() (ui.Place, bool) {
	if b.asked == nil {
		return ui.Place{}, false
	}
	return *b.asked, true
}

func (b *mailBackend) join(session, block, stateDir string, tell func(ui.Msg)) (leave func()) {
	b.waiting.tell = tell
	return b.shared.join(session, block, stateDir, tell)
}

func (b *mailBackend) pause(until time.Time) { b.shared.pause(until) }

func (b *mailBackend) run(cmd ui.Cmd) ui.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	ctx, over := b.waiting.start(ctx)
	defer over()
	if load, ok := cmd.(ui.LoadFolders); ok {
		return b.loadFolders(ctx, load)
	}
	msg, err := b.do(ctx, cmd)
	if err != nil {
		return b.failed(cmd, err)
	}
	return msg
}

// do carries out a command that names a folder or a message.
func (b *mailBackend) do(ctx context.Context, cmd ui.Cmd) (ui.Msg, error) {
	if b.conn.superseded.Load() {
		return nil, errOtherAccount
	}
	server := b.conn.backend
	switch cmd := cmd.(type) {
	case ui.Handoff:
		return b.handoff(ctx, cmd)
	case ui.Compose:
		return b.compose(ctx, cmd)
	case ui.LoadFolder:
		folder, err := b.epoch.folder(cmd.ID)
		if err != nil {
			return nil, err
		}
		page := mail.Page{Offset: cmd.Offset, Limit: cmd.Limit,
			Through: mail.MessageID{UIDValidity: cmd.Through.UIDValidity, UID: cmd.Through.UID}}
		var summaries []mail.Summary
		var total int
		switch source := cmd.Source.(type) {
		case nil:
			summaries, total, err = server.List(ctx, folder, page)
			if err == nil && page.Offset == 0 {
				b.conn.known.setList(folder, listing{summaries, total})
			}
		case ui.Search:
			summaries, total, err = server.Search(ctx, folder, source.Query, page)
		}
		if err != nil {
			return nil, err
		}
		return ui.FolderLoaded{Request: cmd, Rows: rows(b.epoch, summaries, time.Now()), Total: total}, nil
	case ui.OpenMessage:
		id, err := b.epoch.message(cmd.Folder, cmd.ID)
		if err != nil {
			return nil, err
		}
		return b.open(ctx, cmd.Folder, id)
	case ui.OpenPlace:
		folder, err := b.epoch.folder(cmd.Folder)
		if err != nil {
			return nil, err
		}
		return b.open(ctx, cmd.Folder, mail.MessageID{Folder: folder, UIDValidity: cmd.At.UIDValidity, UID: cmd.At.UID})
	case ui.SetFlag:
		return ui.Changed{Cmd: cmd}, b.setFlags(ctx, []ui.SetFlag{cmd})
	case ui.Move:
		id, err := b.epoch.message(cmd.Folder, cmd.ID)
		if err != nil {
			return nil, err
		}
		dest, err := b.epoch.folder(cmd.Dest)
		if err != nil {
			return nil, err
		}
		return ui.Changed{Cmd: cmd}, b.conn.known.change(func() error { return server.Move(ctx, id, dest) },
			[]mail.MessageID{id}, func(*mail.Summary) bool { return false })
	}
	panic(fmt.Sprintf("no such command: %T", cmd))
}

// open answers with a message, which never changes under its ID, so one that a
// block has shown is not fetched again.
func (b *mailBackend) open(ctx context.Context, folder ui.FolderID, id mail.MessageID) (ui.Msg, error) {
	message, ok := b.conn.known.message(id)
	if !ok || b.conn.superseded.Load() { // then Fetch fails, as it should
		var err error
		if message, err = b.conn.backend.Fetch(ctx, id); err != nil {
			return nil, err
		}
		b.conn.known.keep(message)
	}
	parsed, err := render.Parse(message.Raw)
	if err != nil {
		return nil, err
	}
	row := rows(b.epoch, []mail.Summary{message.Summary}, time.Now())[0]
	return ui.MessageLoaded{Folder: folder, ID: row.ID, Row: row, Mail: parsed, Raw: message.Raw}, nil
}

func (b *mailBackend) known(cmd ui.Cmd) ui.Msg {
	load, ok := cmd.(ui.LoadFolder)
	if !ok || load.Source != nil || load.Offset != 0 || b.conn.superseded.Load() {
		return nil
	}
	folder, err := b.epoch.folder(load.ID)
	if err != nil {
		return nil
	}
	list, ok := b.conn.known.list(folder)
	if !ok {
		return nil
	}
	return ui.FolderLoaded{Request: load, Rows: rows(b.epoch, list.summaries, time.Now()), Total: list.total, Known: true}
}

// markRead marks messages of one folder read in one request, and answers each
// command.
func (b *mailBackend) markRead(cmds []ui.SetFlag) []ui.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	err := b.setFlags(ctx, cmds)
	var out []ui.Msg
	for _, cmd := range cmds {
		if err != nil {
			out = append(out, b.failed(cmd, err))
		} else {
			out = append(out, ui.Changed{Cmd: cmd})
		}
	}
	return out
}

// setFlags carries out cmds, which differ only in the message of one folder.
func (b *mailBackend) setFlags(ctx context.Context, cmds []ui.SetFlag) error {
	if b.conn.superseded.Load() {
		return errOtherAccount
	}
	ids := make([]mail.MessageID, len(cmds))
	for i, cmd := range cmds {
		id, err := b.epoch.message(cmd.Folder, cmd.ID)
		if err != nil {
			return err
		}
		ids[i] = id
	}
	add, remove := imapFlags[cmds[0].Flag], mail.Flags(0)
	if !cmds[0].On {
		add, remove = remove, add
	}
	return b.conn.known.change(func() error { return b.conn.backend.SetFlags(ctx, ids, add, remove) }, ids, func(s *mail.Summary) bool {
		s.Flags = s.Flags&^remove | add
		return true
	})
}

// loadFolders reads the config file each time, so that a corrected one takes
// effect without a restart.
func (b *mailBackend) loadFolders(ctx context.Context, cmd ui.LoadFolders) ui.Msg {
	if b.invalid != nil {
		invalid := *b.invalid
		invalid.Request = cmd
		return invalid
	}
	if cmd.Account != "" {
		b.name = cmd.Account
	}
	listed := ui.Accounts{Current: b.name}
	setup := func(problem, fix string) ui.Msg {
		return ui.SetupNeeded{File: b.file, Problem: problem, Fix: fix, Request: cmd, Accounts: listed}
	}
	accounts, err := config.Load(b.file)
	var unsafe *config.UnsafeError
	switch {
	case errors.As(err, &unsafe):
		return setup(fmt.Sprintf("%s %s. The config file names commands that rex-mail runs.", unsafe.Path, unsafe.Problem),
			fmt.Sprintf("Run %s, then press ctrl+r.", unsafe.Fix))
	case errors.Is(err, fs.ErrNotExist):
		return setup("The file does not exist.", "Run rex-mailctl config init or rex-mailctl import aerc, edit the file, then press ctrl+r.")
	case err != nil:
		return setup(strings.TrimPrefix(err.Error(), b.file+": "), "Correct the file, then press ctrl+r.")
	}
	for _, a := range accounts {
		listed.All = append(listed.All, ui.Account{Name: a.Name, Email: a.Email, Unwatched: a.Unwatched})
	}
	b.shared.watchInboxes(b.file, accounts)
	i := 0
	if b.name != "" {
		i = slices.IndexFunc(accounts, func(a config.Account) bool { return a.Name == b.name })
		if i < 0 && cmd.Fallback {
			b.name, i = "", 0
		}
		if i < 0 {
			return setup(fmt.Sprintf("It has no account named %q.", b.name),
				"Add the account and press ctrl+r, or create a block with the name of one that is there.")
		}
	}
	listed.Current = accounts[i].Name
	conn := b.shared.to(b.file, accounts, i)
	changed := b.conn != nil && b.conn.fingerprint != conn.fingerprint
	if b.conn == nil || changed {
		b.epoch++
		b.latest.Store(int64(b.epoch))
	}
	b.conn = conn

	folders := conn.known.folderList()
	if folders == nil {
		if folders, err = conn.backend.FolderNames(ctx); err != nil {
			failed := b.failed(cmd, err)
			failed.Stale = changed // what is on screen is of the account before
			failed.Accounts = listed
			return failed
		}
		conn.known.setFolders(folders)
		b.shared.answered(accountKey{b.file, accounts[i].Name})
	}
	return ui.FoldersLoaded{Folders: uiFolders(b.epoch, folders), Request: cmd, Accounts: listed, Uncounted: true}
}

func (b *mailBackend) recount(said ui.FoldersLoaded) func() (ui.Msg, func() bool) {
	conn, epoch := b.conn, b.epoch
	return func() (ui.Msg, func() bool) {
		folders, err := conn.recounted()
		current := func() bool { return b.latest.Load() == int64(epoch) && !conn.superseded.Load() }
		if err != nil {
			failed := conn.failed(said.Request, b.file, err)
			failed.Accounts = said.Accounts
			return failed, current
		}
		b.shared.answered(accountKey{b.file, conn.account.Name})
		said.Folders, said.Uncounted = uiFolders(epoch, folders), false
		return said, current
	}
}

func (b *mailBackend) failed(cmd ui.Cmd, err error) ui.Failed { return b.conn.failed(cmd, b.file, err) }

// failed words an error for the screen. file is the config file.
func (c *connection) failed(cmd ui.Cmd, file string, err error) ui.Failed {
	failed := ui.Failed{Cmd: cmd}
	// A call that another block's reload cut short fails for that reason.
	if c.superseded.Load() {
		err = errOtherAccount
	}
	switch {
	case errors.Is(err, errOtherAccount):
		failed.Text, failed.Stale = "The account changed, so what was listed no longer holds.", true
	case errors.Is(err, mail.ErrAuth):
		failed.Text = fmt.Sprintf("Sign-in failed. Check the password of account %q in %s.\n(%v)", c.account.Name, file, err)
	case errors.Is(err, mail.ErrOffline):
		failed.Text = fmt.Sprintf("Cannot reach %s.\n(%v)", c.account.Addr(), err)
	case errors.Is(err, mail.ErrStale):
		failed.Text, failed.Stale, failed.Gone = "The folder changed on the server, so it is listed again.", true, true
	case errors.Is(err, mail.ErrNotFound):
		failed.Gone = true
		failed.Text = "That folder or message is no longer on the server."
	case errors.Is(err, context.DeadlineExceeded):
		failed.Text = "The server took too long to answer."
	default:
		failed.Text = err.Error()
	}
	return failed
}

var imapFlags = map[ui.Flag]mail.Flags{ui.FlagRead: mail.Seen, ui.FlagStar: mail.Flagged}

var uiRoles = map[mail.Role]ui.Role{mail.RoleInbox: ui.RoleInbox, mail.RoleArchive: ui.RoleArchive, mail.RoleAll: ui.RoleAll, mail.RoleTrash: ui.RoleTrash, mail.RoleDrafts: ui.RoleDrafts}

// uiFolders is the folders as listed, with the inbox first.
func uiFolders(e epoch, folders []mail.Folder) []ui.Folder {
	var out []ui.Folder
	for _, f := range folders {
		folder := ui.Folder{ID: e.folderID(f.Name), Key: f.Name, Name: term.Clean(cmp.Or(f.Alias, f.Name), 0), Unread: f.Unread, Role: uiRoles[f.Role]}
		if f.Role == mail.RoleInbox {
			folder.Name = term.Clean(cmp.Or(f.Alias, "Inbox"), 0)
			out = slices.Insert(out, 0, folder)
			continue
		}
		out = append(out, folder)
	}
	return out
}

func rows(e epoch, summaries []mail.Summary, now time.Time) []ui.Row {
	var out []ui.Row
	for _, s := range summaries {
		row := ui.Row{
			ID:            e.messageID(s.ID),
			UIDValidity:   s.ID.UIDValidity,
			UID:           s.ID.UID,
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

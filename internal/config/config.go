// Package config reads the configuration file.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Version is the format of the file that this package reads.
const Version = 1

// File is the configuration file as written. Parse turns it into Accounts,
// which are what the rest of the program uses.
type File struct {
	Version int           `toml:"version"`
	Notify  *NotifyEntry  `toml:"notify,omitempty"`
	Handoff *HandoffEntry `toml:"handoff,omitempty"`
	Compose *ComposeEntry `toml:"compose,omitempty"`
	Account []Entry       `toml:"account"`
}

// HandoffEntry is the handoff table as written.
type HandoffEntry struct {
	Command Command `toml:"command"`
}

// Handoff is the command that the file at path names to hand a message to, or
// nil when it names none. It reads the file as Read does.
func Handoff(path string) (Command, error) {
	data, err := Read(path)
	if err != nil {
		return nil, err
	}
	file, _, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if file.Handoff == nil {
		return nil, nil
	}
	return file.Handoff.Command, nil
}

// ComposeEntry is the compose table as written.
type ComposeEntry struct {
	Editor          Command `toml:"editor"`
	UndoSeconds     *int    `toml:"undo_seconds"`
	MaxAttachmentMB *int    `toml:"max_attachment_mb"`
}

// Compose is how mail is written and sent.
type Compose struct {
	Editor Command       // nil leaves it to the login shell's VISUAL or EDITOR
	Undo   time.Duration // how long a send can be taken back
	// MaxAttachments is the most bytes that the attachments of one message
	// may hold together.
	MaxAttachments int64
}

// ComposeSettings is the compose table of the file at path, with what it leaves
// out filled in. It reads the file as Read does.
func ComposeSettings(path string) (Compose, error) {
	out := Compose{Undo: 5 * time.Second, MaxAttachments: 25 << 20}
	data, err := Read(path)
	if err != nil {
		return out, err
	}
	file, _, err := Parse(data)
	if err != nil {
		return out, fmt.Errorf("%s: %w", path, err)
	}
	if c := file.Compose; c != nil {
		out.Editor = c.Editor
		if c.UndoSeconds != nil {
			out.Undo = time.Duration(*c.UndoSeconds) * time.Second
		}
		if c.MaxAttachmentMB != nil {
			out.MaxAttachments = int64(*c.MaxAttachmentMB) << 20
		}
	}
	return out, nil
}

// check refuses values that mean nothing.
func (c *ComposeEntry) check(editor bool) error {
	switch {
	case c == nil:
	case editor && (len(c.Editor) == 0 || c.Editor[0] == ""):
		return errors.New("compose.editor: wants the program and its arguments, such as [\"nvim\"]")
	case c.UndoSeconds != nil && (*c.UndoSeconds < 0 || *c.UndoSeconds > 600):
		return errors.New("compose.undo_seconds: wants 0 to 600")
	case c.MaxAttachmentMB != nil && (*c.MaxAttachmentMB < 1 || *c.MaxAttachmentMB > 1024):
		return errors.New("compose.max_attachment_mb: wants 1 to 1024")
	}
	return nil
}

// NotifyEntry is the notify table as written.
type NotifyEntry struct {
	NewMail *NotifyMode `toml:"new_mail"`
}

// Entry is one [[account]] table as written.
type Entry struct {
	Name          string       `toml:"name"`
	Email         string       `toml:"email"`
	DisplayName   string       `toml:"display-name"`
	From          string       `toml:"from"`
	Addresses     []string     `toml:"addresses"`
	Provider      Provider     `toml:"provider"`
	Enabled       *bool        `toml:"enabled"`
	DefaultFolder string       `toml:"default-folder"`
	CheckInterval string       `toml:"check-interval"`
	Password      *Secret      `toml:"password"`
	IMAP          *ServerEntry `toml:"imap"`
	SMTP          *SMTPEntry   `toml:"smtp"`
	// SMTPPassword is the older spelling of smtp.password.
	SMTPPassword *Secret       `toml:"smtp-password"`
	Folders      *FoldersEntry `toml:"folders"`
	Notify       *bool         `toml:"notify,omitempty"`
}

// ServerEntry is an imap or smtp table as written.
type ServerEntry struct {
	Host     string `toml:"host"`
	Port     *int   `toml:"port"`
	Security string `toml:"security"`
	Username string `toml:"username"`
}

// SMTPEntry is an smtp table as written.
type SMTPEntry struct {
	ServerEntry
	Password *Secret `toml:"password"`
}

// Secret is a password table as written. Exactly one of its fields is set.
type Secret struct {
	Keychain *Keychain `toml:"keychain"`
	Command  Command   `toml:"command"`
	Env      Env       `toml:"env"`
}

// ErrNoneEnabled is what Parse returns for a file that is otherwise good.
var ErrNoneEnabled = errors.New("no account is enabled")

// DefaultPath is $XDG_CONFIG_HOME/rex-mail/config.toml, falling back to
// ~/.config when XDG_CONFIG_HOME is unset or relative.
func DefaultPath() (string, error) {
	dir, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "rex-mail", "config.toml"), nil
}

// Home is the directory that configuration files are kept under.
func Home() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config"), nil
}

// Load reads the file at path and returns its enabled accounts, at least one.
// It reads the file as Read does.
func Load(path string) ([]Account, error) {
	data, err := Read(path)
	if err != nil {
		return nil, err
	}
	_, accounts, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return accounts, nil
}

// Parse validates the content of a configuration file. It returns the file as
// written and its enabled accounts.
func Parse(data []byte) (File, []Account, error) {
	text := string(data)
	var raw map[string]any
	if _, err := toml.Decode(text, &raw); err != nil {
		return File{}, nil, syntaxError(err)
	}
	if err := refuseSecretStrings(raw); err != nil {
		return File{}, nil, err
	}
	var file File
	md, err := toml.Decode(text, &file)
	if err != nil {
		return File{}, nil, err
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		return File{}, nil, unknownKey(text, unknown[0])
	}
	switch {
	case !md.IsDefined("version"):
		return File{}, nil, fmt.Errorf("missing \"version\" (add version = %d at the top)", Version)
	case file.Version != Version:
		return File{}, nil, fmt.Errorf("version %d is not supported, only %d", file.Version, Version)
	case len(file.Account) == 0:
		return File{}, nil, errors.New("no [[account]] entries")
	}
	if err := file.Compose.check(md.IsDefined("compose", "editor")); err != nil {
		return File{}, nil, err
	}
	if h := file.Handoff; h != nil && (len(h.Command) == 0 || h.Command[0] == "") {
		return File{}, nil, errors.New("handoff.command: names no program")
	}
	mode := NotifyMark
	if file.Notify != nil && file.Notify.NewMail != nil {
		switch mode = *file.Notify.NewMail; mode {
		case NotifyMark, NotifyOff:
		default:
			return File{}, nil, fmt.Errorf("notify.new_mail: unknown %q (want %s or %s)", mode, NotifyMark, NotifyOff)
		}
	}
	var accounts []Account
	seen := map[string]bool{}
	for i, e := range file.Account {
		if e.Name == "" {
			return File{}, nil, fmt.Errorf("account %d: missing \"name\"", i+1)
		}
		if seen[e.Name] {
			return File{}, nil, fmt.Errorf("account %d: name %q is used twice", i+1, e.Name)
		}
		seen[e.Name] = true
		// A disabled account may be unfinished.
		if e.Enabled != nil && !*e.Enabled {
			continue
		}
		account, err := e.account()
		if err != nil {
			return File{}, nil, fmt.Errorf("account %d (%q): %w", i+1, e.Name, err)
		}
		account.NewMail = mode
		if e.Notify != nil && !*e.Notify {
			account.NewMail, account.Unwatched = NotifyOff, true
		}
		accounts = append(accounts, account)
	}
	if len(accounts) == 0 {
		return file, nil, ErrNoneEnabled
	}
	return file, accounts, nil
}

// syntaxError withholds the parser's words about a password, which may quote
// what was typed there.
func syntaxError(err error) error {
	var parse toml.ParseError
	if errors.As(err, &parse) && strings.Contains(parse.LastKey, "password") {
		return fmt.Errorf("toml: line %d: cannot parse %q", parse.Position.Line, parse.LastKey)
	}
	return err
}

// refuseSecretStrings explains the two mistakes that the decoder would only
// call a type mismatch: a password, or a command, written as a string.
func refuseSecretStrings(raw map[string]any) error {
	accounts, _ := raw["account"].([]map[string]any)
	for i, account := range accounts {
		smtp, _ := account["smtp"].(map[string]any)
		for key, value := range map[string]any{
			"password": account["password"], "smtp-password": account["smtp-password"], "smtp.password": smtp["password"],
		} {
			var problem string
			switch value := value.(type) {
			case string:
				problem = fmt.Sprintf("%s: a password is not written in this file. Name where it is kept: "+
					"%[1]s.keychain = { service = \"...\", account = \"...\" }, %[1]s.command = [\"...\"] or %[1]s.env = \"...\"", key)
			case map[string]any:
				if _, ok := value["command"].(string); ok {
					problem = fmt.Sprintf("%s.command: write the program and its arguments as an array, "+
						"such as [\"pass\", \"show\", \"mail/work\"]. No shell reads it", key)
				}
			}
			if problem != "" {
				name, _ := account["name"].(string)
				return fmt.Errorf("account %d (%q): %s", i+1, name, problem)
			}
		}
	}
	return nil
}

type rejected struct{}

func (rejected) UnmarshalTOML(any) error { return errors.New("unknown key") }

// unknownKey builds the error for a key the file format does not have. The
// decoder only tells a line number through a decode error, so this decodes down
// to the key again, into a type that refuses it.
func unknownKey(data string, key toml.Key) error {
	var top map[string]toml.Primitive
	md, err := toml.Decode(data, &top)
	if err != nil {
		return err
	}
	value := top[key[0]]
	for _, part := range key[1:] {
		var tables []map[string]toml.Primitive
		if md.PrimitiveDecode(value, &tables) != nil {
			var table map[string]toml.Primitive
			if err := md.PrimitiveDecode(value, &table); err != nil {
				return err
			}
			tables = []map[string]toml.Primitive{table}
		}
		for _, table := range tables {
			if v, ok := table[part]; ok {
				value = v
			}
		}
	}
	return md.PrimitiveDecode(value, &rejected{})
}

// Package config reads the accounts file.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BurntSushi/toml"
)

// Security is how the connection to the server is protected.
type Security uint8

const (
	TLS      Security = iota // TLS from the first byte
	StartTLS                 // plain connection upgraded with STARTTLS
	Insecure                 // no encryption, allowed for loopback hosts only
)

// Account is one mail account. Load returns only complete ones.
type Account struct {
	Name     string
	Email    string
	Host     string
	Port     uint16
	Username string
	Security Security
	// Folders limits the folders shown to these names. Empty shows all.
	Folders []string

	passwordCmd string
}

// Addr is the server's host:port.
func (a Account) Addr() string {
	return net.JoinHostPort(a.Host, strconv.Itoa(int(a.Port)))
}

// DefaultPath is $XDG_CONFIG_HOME/rex-mail/accounts.toml, falling back to
// ~/.config when XDG_CONFIG_HOME is unset or relative.
func DefaultPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "rex-mail", "accounts.toml"), nil
}

type entry struct {
	Name        string   `toml:"name"`
	Provider    string   `toml:"provider"`
	Email       string   `toml:"email"`
	Host        string   `toml:"host"`
	Port        *int     `toml:"port"`
	Username    string   `toml:"username"`
	Security    string   `toml:"security"`
	PasswordCmd string   `toml:"password-cmd"`
	Folders     []string `toml:"folders"`
}

// Load reads and validates the accounts file at path.
func Load(path string) ([]Account, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	accounts, err := parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return accounts, nil
}

func parse(data string) ([]Account, error) {
	var file struct {
		Account []entry `toml:"account"`
	}
	md, err := toml.Decode(data, &file)
	if err != nil {
		return nil, err
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		return nil, unknownKey(data, unknown[0])
	}
	if len(file.Account) == 0 {
		return nil, errors.New("no [[account]] entries")
	}
	accounts := make([]Account, 0, len(file.Account))
	seen := map[string]bool{}
	for i, e := range file.Account {
		account, err := e.account()
		if err != nil {
			return nil, fmt.Errorf("account %d (%q): %w", i+1, e.Name, err)
		}
		if seen[account.Name] {
			return nil, fmt.Errorf("account %d: name %q is used twice", i+1, account.Name)
		}
		seen[account.Name] = true
		accounts = append(accounts, account)
	}
	return accounts, nil
}

func (e entry) account() (Account, error) {
	a := Account{
		Name:        e.Name,
		Email:       e.Email,
		Host:        e.Host,
		Port:        993,
		Username:    e.Username,
		Folders:     e.Folders,
		passwordCmd: e.PasswordCmd,
	}
	switch e.Provider {
	case "":
	case "gmail":
		if a.Host == "" {
			a.Host = "imap.gmail.com"
		}
	default:
		return Account{}, fmt.Errorf("unknown provider %q", e.Provider)
	}
	for _, field := range []struct{ key, value string }{
		{"name", a.Name}, {"email", a.Email}, {"host", a.Host}, {"password-cmd", a.passwordCmd},
	} {
		if field.value == "" {
			return Account{}, fmt.Errorf("missing %q", field.key)
		}
	}
	if a.Username == "" {
		a.Username = a.Email
	}
	if e.Port != nil {
		if *e.Port < 1 || *e.Port > 65535 {
			return Account{}, fmt.Errorf("port %d is out of range", *e.Port)
		}
		a.Port = uint16(*e.Port)
	}
	switch e.Security {
	case "", "tls":
		a.Security = TLS
	case "starttls":
		a.Security = StartTLS
	case "insecure":
		if ip := net.ParseIP(a.Host); a.Host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return Account{}, fmt.Errorf("security \"insecure\" is only allowed for localhost, not %q", a.Host)
		}
		a.Security = Insecure
	default:
		return Account{}, fmt.Errorf("unknown security %q (want tls, starttls or insecure)", e.Security)
	}
	return a, nil
}

type rejected struct{}

func (rejected) UnmarshalTOML(any) error { return errors.New("unknown key") }

// unknownKey builds the error for a key the file format does not have. The
// decoder only tells a line number through a decode error, so this decodes the
// key again into a type that refuses it.
func unknownKey(data string, key toml.Key) error {
	var top map[string]toml.Primitive
	md, err := toml.Decode(data, &top)
	if err != nil {
		return err
	}
	value := top[key[0]]
	if len(key) > 1 {
		var tables []map[string]toml.Primitive
		if err := md.PrimitiveDecode(value, &tables); err != nil {
			return err
		}
		for _, table := range tables {
			if v, ok := table[key[1]]; ok {
				value = v
			}
		}
	}
	return md.PrimitiveDecode(value, &rejected{})
}

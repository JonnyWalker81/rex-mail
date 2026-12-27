package aercimport

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"rex-mail/internal/config"
	"rex-mail/internal/term"
)

// Render writes f as TOML, with each note as a comment above its account.
func Render(f config.File, notes []Note) []byte {
	var b bytes.Buffer
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	comment := func(text string) {
		// A TOML comment may not hold control characters.
		line("# %s", term.Clean(text, ' '))
	}

	comment("rex-mail configuration, imported from aerc.")
	comment("rex-mail keeps no passwords in its own keys. Commands are copied as written,")
	comment("so check that none has a password in it.")
	// Notes without a table to sit above go at the top.
	for _, n := range notes {
		if !slices.ContainsFunc(f.Account, func(e config.Entry) bool { return e.Name == n.Account }) {
			comment(n.String())
		}
	}
	line("version = %d", f.Version)

	text := func(key, value string) {
		if value != "" {
			line("%s = %s", key, quote(value))
		}
	}
	array := func(key string, values []string) {
		if values != nil {
			line("%s = %s", key, quoteAll(values))
		}
	}
	secret := func(key string, s *config.Secret) {
		switch {
		case s.Keychain != nil:
			line("%s.keychain = { service = %s, account = %s }", key, quote(s.Keychain.Service), quote(s.Keychain.Account))
		case s.Command != nil:
			line("%s.command = %s", key, quoteAll(s.Command))
		default:
			line("%s.env = %s", key, quote(string(s.Env)))
		}
	}
	server := func(key string, s *config.ServerEntry) {
		if s == nil {
			return
		}
		var fields []string
		if s.Host != "" {
			fields = append(fields, "host = "+quote(s.Host))
		}
		if s.Port != nil {
			fields = append(fields, "port = "+strconv.Itoa(*s.Port))
		}
		if s.Security != "" {
			fields = append(fields, "security = "+quote(s.Security))
		}
		if s.Username != "" {
			fields = append(fields, "username = "+quote(s.Username))
		}
		line("%s = %s", key, inline(fields))
	}

	for _, e := range f.Account {
		line("")
		for _, n := range notes {
			if n.Account == e.Name {
				n.Account = "" // the table says which
				comment(n.String())
			}
		}
		line("[[account]]")
		text("name", e.Name)
		if e.Enabled != nil {
			line("enabled = %t", *e.Enabled)
		}
		text("email", e.Email)
		text("display-name", e.DisplayName)
		text("from", e.From)
		text("provider", string(e.Provider))
		text("default-folder", e.DefaultFolder)
		text("check-interval", e.CheckInterval)
		placeholder := fmt.Sprintf(".keychain = { service = \"rex-mail\", account = %s }", quote(e.Email))
		if e.Password != nil {
			secret("password", e.Password)
		} else {
			comment("password" + placeholder)
		}
		server("imap", e.IMAP)
		// Dotted keys, since an inline table could not take the password.
		if s := e.SMTP; s != nil {
			text("smtp.host", s.Host)
			if s.Port != nil {
				line("smtp.port = %d", *s.Port)
			}
			text("smtp.security", s.Security)
			text("smtp.username", s.Username)
			if s.Password != nil {
				secret("smtp.password", s.Password)
			}
		}
		if folders := e.Folders; folders != nil {
			array("folders.order", folders.Order)
			array("folders.only", folders.Only)
			array("folders.hide", folders.Hide)
			if folders.Aliases != nil {
				var fields []string
				for _, shown := range slices.Sorted(maps.Keys(folders.Aliases)) {
					fields = append(fields, quote(shown)+" = "+quote(folders.Aliases[shown]))
				}
				line("folders.aliases = %s", inline(fields))
			}
			if r := folders.Roles; r != nil {
				var fields []string
				for _, role := range [][2]string{{"archive", r.Archive}, {"trash", r.Trash}, {"drafts", r.Drafts}, {"sent", r.Sent}, {"junk", r.Junk}} {
					if role[1] != "" {
						fields = append(fields, role[0]+" = "+quote(role[1]))
					}
				}
				line("folders.roles = %s", inline(fields))
			}
		}
	}
	return b.Bytes()
}

func inline(fields []string) string {
	if len(fields) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(fields, ", ") + " }"
}

// quote is s as a TOML basic string.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case unicode.IsControl(r):
			fmt.Fprintf(&b, "\\u%04X", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func quoteAll(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = quote(v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

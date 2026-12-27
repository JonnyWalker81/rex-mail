package config

import (
	"fmt"
	"maps"
	"slices"

	"rex-mail/internal/mail"
)

// FoldersEntry is a folders table as written. Where it names a folder, it may
// use the server's name or an alias.
type FoldersEntry struct {
	Order   []string          `toml:"order"`
	Only    []string          `toml:"only"`
	Hide    []string          `toml:"hide"`
	Aliases map[string]string `toml:"aliases"` // shown name = server name
	Roles   *RolesEntry       `toml:"roles"`
}

// RolesEntry is a folders.roles table as written.
type RolesEntry struct {
	Archive string `toml:"archive"`
	Trash   string `toml:"trash"`
	Drafts  string `toml:"drafts"`
	Sent    string `toml:"sent"`
	Junk    string `toml:"junk"`
}

// Folders is how an account's folders are to be listed. Every folder is named
// as the server names it.
type Folders struct {
	Order   []string             // listed first, in this order
	Only    []string             // if any, no other folder is listed
	Hide    []string             // never listed
	Aliases map[string]string    // what to call a folder instead
	Roles   map[string]mail.Role // overrides what the server says
}

// Shows reports whether the folder is to be listed.
func (f Folders) Shows(name string) bool {
	return !slices.Contains(f.Hide, name) && (len(f.Only) == 0 || slices.Contains(f.Only, name))
}

// parse returns the folders and resolve, which gives the server's name for a
// name that may be an alias. The receiver may be nil.
func (e *FoldersEntry) parse() (folders Folders, resolve func(string) string, err error) {
	if e == nil {
		e = &FoldersEntry{}
	}
	resolve = func(name string) string {
		if server, ok := e.Aliases[name]; ok {
			return server
		}
		return name
	}
	for _, shown := range slices.Sorted(maps.Keys(e.Aliases)) {
		server := e.Aliases[shown]
		if shown == "" || server == "" {
			return Folders{}, nil, fmt.Errorf("folders.aliases: %q = %q has an empty name", shown, server)
		}
		if other, ok := folders.Aliases[server]; ok {
			return Folders{}, nil, fmt.Errorf("folders.aliases: %q and %q both name %q", other, shown, server)
		}
		if folders.Aliases == nil {
			folders.Aliases = map[string]string{}
		}
		folders.Aliases[server] = shown
	}
	all := func(names []string) (out []string) {
		for _, name := range names {
			out = append(out, resolve(name))
		}
		return out
	}
	folders.Order, folders.Only, folders.Hide = all(e.Order), all(e.Only), all(e.Hide)

	if e.Roles == nil {
		return folders, resolve, nil
	}
	folders.Roles = map[string]mail.Role{}
	for _, r := range []struct {
		role mail.Role
		name string
	}{
		{mail.RoleArchive, e.Roles.Archive},
		{mail.RoleTrash, e.Roles.Trash},
		{mail.RoleDrafts, e.Roles.Drafts},
		{mail.RoleSent, e.Roles.Sent},
		{mail.RoleJunk, e.Roles.Junk},
	} {
		if r.name == "" {
			continue
		}
		server := resolve(r.name)
		if other, ok := folders.Roles[server]; ok {
			return Folders{}, nil, fmt.Errorf("folders.roles: %q is both %s and %s", server, other, r.role)
		}
		folders.Roles[server] = r.role
	}
	return folders, resolve, nil
}

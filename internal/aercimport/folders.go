package aercimport

import (
	"maps"
	"slices"
	"strings"

	"rex-mail/internal/config"
)

// folders converts the keys about folders. aerc and rex-mail both let these
// use the shown names of a folder map, so names are copied as written.
func (a *account) folders(e *config.Entry) {
	f := config.FoldersEntry{Aliases: a.folderMap()}
	server := func(name string) string {
		if mapped, ok := f.Aliases[name]; ok {
			return mapped
		}
		return name
	}

	e.DefaultFolder = a.take("default")

	sorted := list(a.take("folders-sort"))
	if a.take("enable-folders-sort") == "false" {
		if sorted != nil {
			a.note("folders-sort", "not used, because enable-folders-sort is false")
		}
	} else {
		f.Order = sorted
	}
	only := list(a.take("folders"))
	if slices.ContainsFunc(only, isPattern) {
		a.note("folders", "patterns (~) are not supported, so every folder is listed")
	} else {
		f.Only = only
	}
	exclude := list(a.take("folders-exclude"))
	if slices.ContainsFunc(exclude, isPattern) {
		a.note("folders-exclude", "patterns (~) are not supported and are left out")
		exclude = slices.DeleteFunc(exclude, isPattern)
	}
	if len(exclude) > 0 {
		f.Hide = exclude
	}

	var roles config.RolesEntry
	taken := map[string]string{} // by server name, the aerc key that gave it a role
	role := func(key, name string, into *string) {
		if name == "" {
			return
		}
		if other, ok := taken[server(name)]; ok {
			a.note(key, "names the same folder as %s, so it is left out", other)
			return
		}
		taken[server(name)], *into = key, name
		if slices.ContainsFunc(f.Hide, func(h string) bool { return server(h) == server(name) }) {
			a.note(key, "names a folder that is hidden, so no key will move mail there")
		}
	}
	archive := a.take("archive")
	// Gmail's All Mail is the archive of a gmail account without being told.
	if e.Provider != config.Gmail || !allMail(server(archive)) {
		role("archive", archive, &roles.Archive)
	}
	role("postpone", a.take("postpone"), &roles.Drafts)
	if sent := list(a.take("copy-to")); len(sent) > 0 {
		role("copy-to", sent[0], &roles.Sent)
		if len(sent) > 1 {
			a.note("copy-to", "only the first folder is kept, as the sent folder")
		}
	}
	if roles != (config.RolesEntry{}) {
		f.Roles = &roles
	}

	if gmailExt := a.take("use-gmail-ext"); gmailExt != "" && (gmailExt != "true" || e.Provider != config.Gmail) {
		a.note("use-gmail-ext", "rex-mail uses Gmail's search whenever the server offers it")
	}
	if f.Order != nil || f.Only != nil || f.Hide != nil || f.Aliases != nil || f.Roles != nil {
		e.Folders = &f
	}
}

func allMail(name string) bool {
	return slices.Contains([]string{"All Mail", "[Gmail]/All Mail", "[Google Mail]/All Mail"}, name)
}

func isPattern(name string) bool { return strings.HasPrefix(name, "~") }

// list splits a comma separated value.
func list(value string) (out []string) {
	for name := range strings.SplitSeq(value, ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// folderMap reads the folder-map file as shown name = server name.
func (a *account) folderMap() map[string]string {
	path := a.take("folder-map")
	if path == "" {
		return nil
	}
	data, err := a.readFile(path)
	if err != nil {
		a.note("folder-map", "cannot read %s, so no aliases were imported: %v", path, err)
		return nil
	}
	aliases := map[string]string{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		shown, server, ok := strings.Cut(line, "=")
		shown, server = strings.TrimSpace(shown), strings.TrimSpace(server)
		switch {
		case !ok || shown == "" || server == "":
			a.note("folder-map", "line %d of %s is not a mapping", i+1, path)
		case strings.Contains(server, "*") || strings.Contains(shown, "*"):
			a.note("folder-map", "line %d of %s: patterns (*) are not supported", i+1, path)
		case shown != server:
			for _, other := range slices.Sorted(maps.Keys(aliases)) {
				if aliases[other] == server && other != shown {
					a.note("folder-map", "%s has two names for %q; %q is kept", path, server, shown)
					delete(aliases, other)
				}
			}
			aliases[shown] = server
		}
	}
	if len(aliases) == 0 {
		return nil
	}
	return aliases
}

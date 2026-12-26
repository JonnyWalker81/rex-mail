package aercimport

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// section is one account of an accounts.conf, or its global options.
type section struct {
	name   string
	keys   []string // in the order first written
	values map[string]string
}

func (s *section) set(key, value string) {
	if _, ok := s.values[key]; !ok {
		s.keys = append(s.keys, key)
	}
	s.values[key] = value
}

// parseINI reads the INI dialect of accounts.conf: full-line comments, "=" or
// ":" after a key, a trailing backslash to go on, and sections that may repeat.
// Errors name the line and never quote it, since it may hold a password.
func parseINI(data []byte) (global *section, accounts []*section, err error) {
	global = &section{values: map[string]string{}}
	current := global
	lines := strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
	for i := 0; i < len(lines); i++ {
		at := i + 1
		line := strings.TrimSpace(lines[i])
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		for strings.HasSuffix(line, `\`) && i+1 < len(lines) {
			i++
			line = strings.TrimSuffix(line, `\`) + strings.TrimSpace(lines[i])
		}
		if line[0] == '[' {
			name, ok := strings.CutSuffix(line[1:], "]")
			if !ok || name == "" {
				return nil, nil, fmt.Errorf("line %d: not a section header", at)
			}
			if name == "DEFAULT" {
				current = global
				continue
			}
			j := slices.IndexFunc(accounts, func(s *section) bool { return s.name == name })
			if j < 0 {
				j = len(accounts)
				accounts = append(accounts, &section{name: name, values: map[string]string{}})
			}
			current = accounts[j]
			continue
		}
		sep := strings.IndexAny(line, "=:")
		if sep < 1 {
			return nil, nil, fmt.Errorf("line %d: neither a section header nor key = value", at)
		}
		current.set(strings.TrimSpace(line[:sep]), unquote(strings.TrimSpace(line[sep+1:])))
	}
	if len(accounts) == 0 {
		return nil, nil, errors.New("no [account] sections")
	}
	return global, accounts, nil
}

// unquote drops quotes that surround a whole value, as aerc's parser does.
func unquote(value string) string {
	if len(value) >= 2 {
		if q := value[:1]; (q == `"` || q == "'" || q == "`") && strings.Index(value[1:], q) == len(value)-2 {
			return value[1 : len(value)-1]
		}
	}
	return value
}

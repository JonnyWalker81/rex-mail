package aercimport

import (
	"path"
	"strings"

	"rex-mail/internal/config"
)

// secretFrom converts a command that aerc runs with sh -c into a password
// source. It returns nil for a command that only prints what is written in it,
// which is a password and not a place where one is kept. shell says that the
// command needs a shell.
func secretFrom(command string) (secret *config.Secret, shell bool) {
	words, plain := split(command)
	if len(words) == 0 {
		return nil, false
	}
	switch path.Base(words[0]) {
	case "echo", "printf":
		return nil, false
	}
	if !plain {
		return &config.Secret{Command: config.Command{"sh", "-c", command}}, true
	}
	if item, ok := keychainItem(words); ok {
		return &config.Secret{Keychain: &item}, false
	}
	return &config.Secret{Command: words}, false
}

// keychainItem reads "security find-generic-password -s S -a A -w". Any other
// option changes which item matches or what is printed, so it is left to run
// as written.
func keychainItem(words []string) (config.Keychain, bool) {
	var item config.Keychain
	if len(words) < 2 || words[0] != "security" && words[0] != "/usr/bin/security" || words[1] != "find-generic-password" {
		return item, false
	}
	printed := false
	for i := 2; i < len(words); i++ {
		switch {
		case words[i] == "-w":
			printed = true
		case words[i] == "-s" && i+1 < len(words):
			i++
			item.Service = words[i]
		case words[i] == "-a" && i+1 < len(words):
			i++
			item.Account = words[i]
		default:
			return item, false
		}
	}
	return item, printed && item.Service != "" && item.Account != ""
}

// split breaks command into words as sh would. plain is false if sh would do
// anything more than that, and then the words are only a rough reading.
func split(command string) (words []string, plain bool) {
	var word strings.Builder
	started, quote := false, rune(0)
	plain = true
	end := func() {
		if started {
			words = append(words, word.String())
			word.Reset()
			started = false
		}
	}
	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote == '\'' && r != '\'', quote == '"' && !strings.ContainsRune("\"\\$`", r):
			word.WriteRune(r)
		case r == quote:
			quote = 0
		case r == '\\' && i+1 < len(runes):
			// Inside double quotes a backslash is literal before most
			// characters.
			if quote == '"' && !strings.ContainsRune("\"\\$`", runes[i+1]) {
				word.WriteRune(r)
			}
			i++
			word.WriteRune(runes[i])
			started = true
		case quote == '"':
			plain = false // $ or a backquote
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == ' ' || r == '\t':
			end()
		default:
			if strings.ContainsRune("|&;<>()$`*?[{}\n", r) || !started && (r == '~' || r == '#' || r == '!') {
				plain = false
			}
			word.WriteRune(r)
			started = true
		}
	}
	end()
	// A first word with "=" sets a variable.
	return words, plain && quote == 0 && len(words) > 0 && !strings.Contains(words[0], "=")
}

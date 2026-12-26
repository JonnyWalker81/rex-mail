package aercimport

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"rex-mail/internal/config"
)

// secretFrom converts a command that aerc runs with sh -c into a password
// source. It returns nil for a command that may hold the password itself, which
// is not a place where one is kept. shell says that the command needs a shell.
func secretFrom(command string) (secret *config.Secret, shell bool) {
	words, plain := split(command)
	if len(words) == 0 || holdsSecret(command) {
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

var (
	// assignment is the start of a command that sets a variable first, or
	// after a word that runs what follows.
	assignment = regexp.MustCompile(`(?:^|[;|&(){}\n\x60])[ \t]*(?:(?:env|export|command|exec|then|do|else|!)[ \t]+(?:-\S+[ \t]+)*)*[A-Za-z_]\w*\+?=`)
	// interpreters run a program that is one of their arguments, under flags
	// that match the pattern.
	interpreters = map[*regexp.Regexp]*regexp.Regexp{
		regexp.MustCompile(`^(?:sh|bash|zsh|dash|ksh|ash|fish|csh|tcsh|python[0-9.]*|pwsh|powershell)$`): regexp.MustCompile(`^-(?:[A-Za-z]*c[A-Za-z]*|Command|EncodedCommand|-command)$`),
		regexp.MustCompile(`^(?:perl|ruby|node|bun|osascript|lua[0-9.]*)$`):                              regexp.MustCompile(`^(?:-[A-Za-z]*[eEp]|--eval|--print)$`),
		regexp.MustCompile(`^php[0-9.]*$`):                                                               regexp.MustCompile(`^-r$`),
		regexp.MustCompile(`^deno$`):                                                                     regexp.MustCompile(`^eval$`),
		regexp.MustCompile(`^[gmn]?awk$`):                                                                regexp.MustCompile(`BEGIN`),
	}
)

// holdsSecret reports whether command may print something that is written in
// it. It errs towards saying so: the account is then left for its owner to
// finish, where a password copied into the new file would go unnoticed.
func holdsSecret(command string) bool {
	if strings.Contains(command, "<<") || assignment.MatchString(command) {
		return true
	}
	// Quotes and backslashes can split a name without changing it.
	words := strings.FieldsFunc(strings.NewReplacer(`'`, "", `"`, "", `\`, "").Replace(command), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(";|&(){}<>$`=", r)
	})
	for i, word := range words {
		name := path.Base(word)
		if word == "echo" || word == "printf" || path.IsAbs(word) && (name == "echo" || name == "printf") {
			return true
		}
		for interpreter, flag := range interpreters {
			if interpreter.MatchString(name) && slices.ContainsFunc(words[i+1:], flag.MatchString) {
				return true
			}
		}
	}
	return false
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
	return words, plain && quote == 0 && len(words) > 0
}

// Package aercimport converts aerc's accounts.conf into a rex-mail config. It
// runs no commands and reads no secrets.
package aercimport

import (
	"fmt"
	netmail "net/mail"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
)

// Note is something that the user should know about the conversion.
type Note struct {
	Account string // "" for the file as a whole
	Key     string // the aerc key, "" for the account as a whole
	Text    string
}

func (n Note) String() string {
	var b strings.Builder
	if n.Account != "" {
		fmt.Fprintf(&b, "account %q: ", n.Account)
	}
	if n.Key != "" {
		b.WriteString(n.Key + ": ")
	}
	b.WriteString(n.Text)
	return b.String()
}

const noEquivalent = "has no rex-mail equivalent"

// Import converts the content of an accounts.conf. readFile reads the files it
// names, such as a folder-map, and is given their paths as written.
//
// An account that lacks something rex-mail needs is written disabled, and one
// that rex-mail cannot read at all is left out. Either way a Note says why.
func Import(accountsConf []byte, readFile func(path string) ([]byte, error)) (config.File, []Note, error) {
	global, sections, err := parseINI(accountsConf)
	if err != nil {
		return config.File{}, nil, err
	}
	file := config.File{Version: config.Version}
	var notes []Note
	read := map[string]bool{} // the keys that some account took
	for _, s := range sections {
		a := &account{section: s, global: global, readFile: readFile, read: read}
		if entry, ok := a.entry(); ok {
			file.Account = append(file.Account, entry)
			for _, key := range s.keys {
				if !a.taken[key] {
					a.note(key, noEquivalent)
				}
			}
		}
		notes = append(notes, a.notes...)
	}
	for _, key := range global.keys {
		if !read[key] {
			notes = append(notes, Note{Key: key, Text: noEquivalent})
		}
	}
	return file, notes, nil
}

// account converts one section.
type account struct {
	section, global *section
	readFile        func(string) ([]byte, error)
	read            map[string]bool
	taken           map[string]bool
	notes           []Note
}

// take returns the value of key, the account's own before the global one.
func (a *account) take(key string) string {
	if a.taken == nil {
		a.taken = map[string]bool{}
	}
	a.taken[key], a.read[key] = true, true
	if value, ok := a.section.values[key]; ok {
		return value
	}
	return a.global.values[key]
}

func (a *account) note(key, format string, args ...any) {
	a.notes = append(a.notes, Note{Account: a.section.name, Key: key, Text: fmt.Sprintf(format, args...)})
}

func (a *account) entry() (config.Entry, bool) {
	e := config.Entry{Name: a.section.name}
	source, ok := a.endpoint("source", a.take("source"), "imap", "imaps")
	if !ok {
		return e, false
	}
	a.identity(&e, source.user)

	if source.host == "imap.gmail.com" {
		e.Provider = config.Gmail
	}
	imap := config.ServerEntry{Host: source.host}
	if e.Provider == config.Gmail {
		imap.Host = ""
	}
	secure := source.base == "imaps"
	imap.Security = a.security("source", source, secure)
	port := source.port
	if port == 0 {
		port = 143
		if secure {
			port = 993
		}
	}
	if port != 993 {
		imap.Port = &port
	}
	if source.user != e.Email {
		imap.Username = source.user
	}
	if imap != (config.ServerEntry{}) {
		e.IMAP = &imap
	}

	command := a.take("source-cred-cmd")
	e.Password = a.secret("source-cred-cmd", command)
	switch {
	case source.oauth:
		a.disable(&e, "source", "OAuth sign-in is not supported yet")
	case e.Password == nil && (source.password || command != ""):
		a.disable(&e, "source", "a password written out was not copied. "+storeHint(e.Email))
	case e.Password == nil:
		a.disable(&e, "source-cred-cmd", "there is no command to get the password with. "+storeHint(e.Email))
	case source.password:
		a.note("source", "the password written in it was not copied; source-cred-cmd is used instead")
	}
	a.outgoing(&e, source)
	a.folders(&e)
	a.interval(&e)
	return e, true
}

func storeHint(email string) string {
	return fmt.Sprintf("Store it with: security add-generic-password -s rex-mail -a %s -w", email)
}

func (a *account) disable(e *config.Entry, key, why string) {
	off := false
	e.Enabled = &off
	a.note(key, "%s. The account is written with enabled = false", why)
}

func (a *account) identity(e *config.Entry, username string) {
	from := a.take("from")
	if address, err := netmail.ParseAddress(from); err == nil {
		e.Email, e.DisplayName = address.Address, address.Name
		return
	}
	if strings.Contains(username, "@") {
		e.Email = username
		a.note("from", "missing or not an address, so email is the user name of source")
		return
	}
	a.disable(e, "from", "missing or not an address. Set email")
}

// secret converts a *-cred-cmd value, which may be empty.
func (a *account) secret(key, command string) *config.Secret {
	secret, shell := secretFrom(command)
	switch {
	case shell:
		a.note(key, "needs a shell, so it is kept as [\"sh\", \"-c\", ...]")
	case secret == nil && command != "":
		a.note(key, "may have a password written out in it, so it was not copied")
	}
	return secret
}

// endpoint is a source or outgoing URL, without the password it may hold.
type endpoint struct {
	base            string // the scheme up to "+"
	modifiers       []string
	user, host      string
	port            int // 0 if the URL has none
	password, oauth bool
}

// endpoint parses value, the value of key. It notes why it cannot, without
// quoting value or a parser that would.
func (a *account) endpoint(key, value string, schemes ...string) (endpoint, bool) {
	scheme, _, found := strings.Cut(value, "://")
	if !found {
		if value == "" {
			a.note(key, "missing, so the account is left out")
		} else {
			a.note(key, "not a URL, so it is left out")
		}
		return endpoint{}, false
	}
	parts := strings.Split(scheme, "+")
	p := endpoint{base: parts[0], modifiers: parts[1:]}
	if !slices.Contains(schemes, p.base) {
		a.note(key, "rex-mail does not support %q, so it is left out", p.base)
		return endpoint{}, false
	}
	p.oauth = slices.Contains(p.modifiers, "oauthbearer") || slices.Contains(p.modifiers, "xoauth2")
	u, err := url.Parse(value)
	// An unencoded "/", "?" or "#" in a password moves the rest of the URL,
	// the password with it, out of place.
	readable := err == nil && u.Hostname() != "" && (u.Path == "" || u.Path == "/") && u.Fragment == "" && (p.oauth || u.RawQuery == "")
	if readable && u.Port() != "" {
		p.port, err = strconv.Atoi(u.Port())
		readable = err == nil && p.port >= 1 && p.port <= 65535
	}
	if !readable {
		a.note(key, "cannot be read as a URL (special characters must be percent-encoded), so it is left out")
		return endpoint{}, false
	}
	p.host, p.user = u.Hostname(), u.User.Username()
	_, p.password = u.User.Password()
	return p, true
}

// security is the security value for p, "" for TLS. secure says that the
// scheme encrypts from the first byte.
func (a *account) security(key string, p endpoint, secure bool) string {
	insecure := slices.Contains(p.modifiers, "insecure")
	switch {
	case secure && insecure:
		a.note(key, "rex-mail always checks the server's certificate")
		return ""
	case secure:
		return ""
	case insecure && config.Loopback(p.host):
		return "insecure"
	case insecure:
		a.note(key, "rex-mail only goes unencrypted to localhost, so this uses STARTTLS")
	}
	return "starttls"
}

// outgoing fills in how e sends, from outgoing and outgoing-cred-cmd. An
// account that rex-mail could not send as aerc does gets no smtp table, and can
// only read.
func (a *account) outgoing(e *config.Entry, source endpoint) {
	value, command := a.take("outgoing"), a.take("outgoing-cred-cmd")
	drop := func() {
		if command != "" {
			a.note("outgoing-cred-cmd", "dropped with outgoing")
		}
	}
	switch {
	case value == "":
		if command != "" {
			a.note("outgoing-cred-cmd", "dropped, because there is no outgoing")
		}
		return
	case !strings.Contains(value, "://"):
		a.note("outgoing", "rex-mail sends over SMTP and runs no sendmail program, so it is left out")
		drop()
		return
	}
	out, ok := a.endpoint("outgoing", value, "smtp", "smtps")
	if !ok {
		drop()
		return
	}
	security := a.security("outgoing", out, out.base == "smtps")
	var why string
	switch {
	case out.oauth:
		why = "OAuth is not supported yet"
	case slices.Contains(out.modifiers, "none"):
		why = "rex-mail only sends signed in"
	case security == "insecure":
		why = "rex-mail only sends encrypted"
	}
	if why != "" {
		a.note("outgoing", "%s, so it is left out", why)
		drop()
		return
	}
	if slices.Contains(out.modifiers, "login") {
		a.note("outgoing", "rex-mail signs in with AUTH PLAIN, not LOGIN")
	}
	smtp := &config.SMTPEntry{ServerEntry: config.ServerEntry{Host: out.host, Security: security}}
	if out.port != 0 {
		smtp.Port = &out.port
	}
	if out.user != e.Email {
		smtp.Username = out.user
	}

	secret := a.secret("outgoing-cred-cmd", command)
	if out.password {
		a.note("outgoing", "the password written in it was not copied")
	}
	switch {
	case secret == nil:
		// The IMAP password would stand in, so only for the same sign-in at the
		// same provider.
		if out.user != "" && out.user != source.user || domain(out.host) != domain(source.host) {
			a.note("outgoing", "it has no password that can be copied, and rex-mail will not send it the IMAP one, so it is left out. "+
				"To send, add smtp.host and smtp.password")
			return
		}
		a.note("outgoing", "smtp uses the IMAP password; set smtp.password if it differs")
	case !reflect.DeepEqual(secret, e.Password):
		smtp.Password = secret
	}
	e.SMTP = smtp
	if from, err := mail.ParseAddresses(a.take("from")); err == nil && len(from) == 1 {
		e.From = mail.FormatAddress(from[0])
	}
}

// domain is the registered domain of host, or host if it has none.
func domain(host string) string {
	if registered, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(host)); err == nil {
		return registered
	}
	return host
}

func (a *account) interval(e *config.Entry) {
	value := a.take("check-mail")
	if value == "" {
		return
	}
	if d, err := time.ParseDuration(value); err != nil || d < time.Second {
		a.note("check-mail", "is not a duration of a second or more, so it is left out")
		return
	}
	e.CheckInterval = value
}

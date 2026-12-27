package config

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"rex-mail/internal/mail"
)

// Provider is the kind of service an account is with.
type Provider string

const (
	Generic Provider = "generic" // any IMAP server
	Gmail   Provider = "gmail"   // fills in Google's hosts
)

// Security is how the connection to the server is protected.
type Security uint8

const (
	TLS      Security = iota // TLS from the first byte
	StartTLS                 // plain connection upgraded with STARTTLS
	Insecure                 // no encryption, allowed for loopback hosts only
)

// Server is where and as whom to connect.
type Server struct {
	Host     string
	Port     uint16
	Username string
	Security Security
}

// Addr is the server's host:port.
func (s Server) Addr() string {
	return net.JoinHostPort(s.Host, strconv.Itoa(int(s.Port)))
}

// SMTP is where an account's mail is sent through. It is always encrypted.
type SMTP struct {
	Server
	Secret SecretSource // nil if the file names none, and then Account.Secret is used
}

// Account is one enabled mail account. Parse returns only complete ones.
type Account struct {
	Name        string
	Email       string
	DisplayName string
	From        mail.Address // who the account's mail is from
	Addresses   []string     // others that reach the account
	Provider    Provider
	Server      // the IMAP server
	Secret      SecretSource
	SMTP        *SMTP // nil if the file has none
	Folders     Folders
	// DefaultFolder is the server's name of the folder to start in, "" for
	// the inbox.
	DefaultFolder string
	// CheckInterval is how often to ask a server without IDLE for changes. 0
	// leaves it to the backend.
	CheckInterval time.Duration
	// NewMail is what is done when mail arrives. It is not part of how the
	// account is reached, so a change of it keeps the connections.
	NewMail NotifyMode `json:"-"`
	// Unwatched says that the file has notify = false for the account: its
	// inbox is left alone, and it is signed in to only when it is shown.
	Unwatched bool `json:"-"`
}

// Own is every address of the account, which a reply to everyone leaves out.
func (a Account) Own() []string {
	return append([]string{a.Email, a.From.Email}, a.Addresses...)
}

// NotifyMode is how Rex is told of new mail.
type NotifyMode string

const (
	NotifyMark NotifyMode = "mark" // the mail tab is marked unread
	NotifyOff  NotifyMode = "off"
)

func (e Entry) account() (Account, error) {
	a := Account{Name: e.Name, Email: e.Email, DisplayName: e.DisplayName, Provider: e.Provider}
	var imapHost, smtpHost string
	switch a.Provider {
	case "", Generic:
		a.Provider = Generic
	case Gmail:
		imapHost, smtpHost = "imap.gmail.com", "smtp.gmail.com"
	default:
		return Account{}, fmt.Errorf("provider: unknown %q (want %s or %s)", a.Provider, Gmail, Generic)
	}
	if a.Email == "" {
		return Account{}, errors.New(`missing "email"`)
	}
	var err error
	if a.Server, err = e.IMAP.server("imap", imapHost, a.Email, func(Security) uint16 { return 993 }); err != nil {
		return Account{}, err
	}
	if a.Secret, err = e.Password.source("password"); err != nil {
		return Account{}, err
	}
	a.From = mail.Address{Name: e.DisplayName, Email: e.Email}
	if e.From != "" {
		from, err := mail.ParseAddresses(e.From)
		if err != nil || len(from) != 1 {
			return Account{}, fmt.Errorf("from: %q is not one address, such as \"Ada <ada@example.org>\"", e.From)
		}
		a.From = from[0]
	}
	for _, address := range e.Addresses {
		if err := mail.CheckEmail(address); err != nil {
			return Account{}, fmt.Errorf("addresses: %w", err)
		}
	}
	a.Addresses = e.Addresses
	switch {
	case e.SMTP != nil:
		if a.SMTP, err = e.smtp(smtpHost, a.Email); err != nil {
			return Account{}, err
		}
	case e.SMTPPassword != nil:
		return Account{}, errors.New("smtp-password without an smtp table")
	}
	folders, resolve, err := e.Folders.parse()
	if err != nil {
		return Account{}, err
	}
	a.Folders, a.DefaultFolder = folders, resolve(e.DefaultFolder)
	if e.CheckInterval != "" {
		a.CheckInterval, err = time.ParseDuration(e.CheckInterval)
		if err != nil || a.CheckInterval < time.Second {
			return Account{}, fmt.Errorf("check-interval: %q is not a duration of a second or more, such as \"5m\"", e.CheckInterval)
		}
	}
	return a, nil
}

// smtp completes the smtp table, which e has.
func (e Entry) smtp(host, email string) (*SMTP, error) {
	server, err := e.SMTP.server("smtp", host, email, func(s Security) uint16 {
		if s == TLS {
			return 465
		}
		return 587
	})
	if err != nil {
		return nil, err
	}
	if server.Security == Insecure {
		return nil, errors.New(`smtp.security: mail is only sent encrypted (want tls or starttls)`)
	}
	smtp := &SMTP{Server: server}
	secret, key := e.SMTP.Password, "smtp.password"
	if e.SMTPPassword != nil {
		if secret != nil {
			return nil, errors.New("smtp.password and smtp-password are the same key; keep smtp.password")
		}
		secret, key = e.SMTPPassword, "smtp-password"
	}
	if secret != nil {
		if smtp.Secret, err = secret.source(key); err != nil {
			return nil, err
		}
	}
	return smtp, nil
}

// server completes the table named key, which may be nil.
func (e *ServerEntry) server(key, host, email string, port func(Security) uint16) (Server, error) {
	if e == nil {
		e = &ServerEntry{}
	}
	s := Server{Host: e.Host, Username: e.Username}
	if s.Host == "" {
		s.Host = host
	}
	if s.Host == "" {
		return Server{}, fmt.Errorf("missing %q", key+".host")
	}
	if s.Username == "" {
		s.Username = email
	}
	switch e.Security {
	case "", "tls":
		s.Security = TLS
	case "starttls":
		s.Security = StartTLS
	case "insecure":
		if !Loopback(s.Host) {
			return Server{}, fmt.Errorf("%s.security: \"insecure\" is only allowed for localhost, not %q", key, s.Host)
		}
		s.Security = Insecure
	default:
		return Server{}, fmt.Errorf("%s.security: unknown %q (want tls, starttls or insecure)", key, e.Security)
	}
	s.Port = port(s.Security)
	if e.Port != nil {
		if *e.Port < 1 || *e.Port > 65535 {
			return Server{}, fmt.Errorf("%s.port: %d is out of range", key, *e.Port)
		}
		s.Port = uint16(*e.Port)
	}
	return s, nil
}

// Loopback reports whether host is this machine.
func Loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

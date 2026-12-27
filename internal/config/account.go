package config

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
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

// SMTP is where an account's mail is sent from. Nothing sends mail yet.
type SMTP struct {
	Server
	Secret SecretSource // nil if the file names none
}

// Account is one enabled mail account. Parse returns only complete ones.
type Account struct {
	Name        string
	Email       string
	DisplayName string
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
	switch {
	case e.SMTP != nil:
		server, err := e.SMTP.server("smtp", smtpHost, a.Email, func(s Security) uint16 {
			if s == TLS {
				return 465
			}
			return 587
		})
		if err != nil {
			return Account{}, err
		}
		a.SMTP = &SMTP{Server: server}
		if e.SMTPPassword != nil {
			if a.SMTP.Secret, err = e.SMTPPassword.source("smtp-password"); err != nil {
				return Account{}, err
			}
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

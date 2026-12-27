package config

import (
	"context"
	"fmt"
)

const redacted = "[redacted]"

// Password is a secret that formatting and encoding cannot print. It holds the
// secret in a closure because fmt reads unexported string fields by reflection,
// without calling their methods.
type Password struct{ reveal func() string }

// Reveal returns the secret, for handing to the server.
func (p Password) Reveal() string {
	if p.reveal == nil {
		return ""
	}
	return p.reveal()
}

func (Password) String() string               { return redacted }
func (Password) GoString() string             { return redacted }
func (Password) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// Password reads the account's password from where it is kept.
func (a Account) Password(ctx context.Context) (Password, error) {
	return a.PasswordFrom(ctx, ThisSystem())
}

// PasswordFrom is Password on system.
func (a Account) PasswordFrom(ctx context.Context, system System) (Password, error) {
	return a.reveal(ctx, system, "password", a.Secret)
}

// SMTPPassword reads the password for sending: the smtp one, or else the
// account's.
func (a Account) SMTPPassword(ctx context.Context) (Password, error) {
	if a.SMTP == nil || a.SMTP.Secret == nil {
		return a.Password(ctx)
	}
	return a.reveal(ctx, ThisSystem(), "smtp.password", a.SMTP.Secret)
}

func (a Account) reveal(ctx context.Context, system System, key string, source SecretSource) (Password, error) {
	secret, err := source.read(ctx, system)
	if err != nil {
		return Password{}, fmt.Errorf("account %q: %s.%s: %w", a.Name, key, source.Kind(), err)
	}
	return Password{reveal: func() string { return secret }}, nil
}

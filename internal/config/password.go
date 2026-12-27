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
	secret, err := a.Secret.read(ctx, system)
	if err != nil {
		return Password{}, fmt.Errorf("account %q: password.%s: %w", a.Name, a.Secret.Kind(), err)
	}
	return Password{reveal: func() string { return secret }}, nil
}

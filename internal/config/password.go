package config

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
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

// Password runs the account's password-cmd with sh -c. The first line of its
// output is the password. Errors never carry any of the output.
func (a Account) Password(ctx context.Context) (Password, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", a.passwordCmd)
	// Stop waiting on a child process that keeps stdout open, such as an agent
	// the command started. ErrWaitDelay means the command itself succeeded.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return Password{}, fmt.Errorf("account %q: password-cmd failed: %w", a.Name, err)
	}
	line, _, _ := strings.Cut(string(out), "\n")
	line = strings.TrimSuffix(line, "\r")
	if line == "" {
		return Password{}, fmt.Errorf("account %q: password-cmd printed no password", a.Name)
	}
	return Password{reveal: func() string { return line }}, nil
}

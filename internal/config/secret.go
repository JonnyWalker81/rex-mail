package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
)

// SecretSource is where a password is kept: a Keychain, a Command or an Env.
type SecretSource interface {
	// Kind is the source's key in the file.
	Kind() string
	read(context.Context, System) (string, error)
}

// Keychain names an item of the system's password store: the macOS Keychain,
// or the Secret Service elsewhere.
type Keychain struct {
	Service string `toml:"service"`
	Account string `toml:"account"`
}

// Command is a program and its arguments, run without a shell. The first line
// it prints is the password.
type Command []string

// Env names an environment variable that holds the password.
type Env string

func (Keychain) Kind() string { return "keychain" }
func (Command) Kind() string  { return "command" }
func (Env) Kind() string      { return "env" }

// System is the machine that passwords are read from.
type System struct {
	OS       string // as runtime.GOOS
	Run      func(ctx context.Context, argv []string) (stdout []byte, err error)
	LookPath func(program string) (string, error)
	Getenv   func(name string) string
}

// ThisSystem is the machine the program runs on.
func ThisSystem() System {
	return System{OS: runtime.GOOS, Run: run, LookPath: exec.LookPath, Getenv: os.Getenv}
}

func run(ctx context.Context, argv []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// Stop waiting on a child process that keeps stdout open, such as an agent
	// the command started. ErrWaitDelay means the command itself succeeded.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return out, err
}

func (k Keychain) read(ctx context.Context, system System) (string, error) {
	if system.OS == "darwin" {
		return Command{"/usr/bin/security", "find-generic-password", "-s", k.Service, "-a", k.Account, "-w"}.read(ctx, system)
	}
	if _, err := system.LookPath("secret-tool"); err != nil {
		return "", errors.New("reading the keychain here needs secret-tool (from libsecret), which is not on PATH")
	}
	return Command{"secret-tool", "lookup", "service", k.Service, "account", k.Account}.read(ctx, system)
}

// read's errors never carry any of the output.
func (c Command) read(ctx context.Context, system System) (string, error) {
	out, err := system.Run(ctx, c)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("%s failed: %w", c[0], err)
	}
	line, _, _ := strings.Cut(string(out), "\n")
	line = strings.TrimSuffix(line, "\r")
	if line == "" {
		return "", fmt.Errorf("%s printed no password", c[0])
	}
	return line, nil
}

func (e Env) read(_ context.Context, system System) (string, error) {
	value := system.Getenv(string(e))
	if value == "" {
		return "", fmt.Errorf("environment variable %s is not set", string(e))
	}
	return value, nil
}

// source parses the table named key, which may be nil.
func (s *Secret) source(key string) (SecretSource, error) {
	if s == nil {
		return nil, fmt.Errorf("missing %q: set %[1]s.keychain, %[1]s.command or %[1]s.env", key)
	}
	var sources []SecretSource
	if s.Keychain != nil {
		sources = append(sources, *s.Keychain)
	}
	if s.Command != nil {
		sources = append(sources, s.Command)
	}
	if s.Env != "" {
		sources = append(sources, s.Env)
	}
	if len(sources) != 1 {
		return nil, fmt.Errorf("%s: wants exactly one of keychain, command and env, not %d", key, len(sources))
	}
	switch source := sources[0].(type) {
	case Keychain:
		if source.Service == "" || source.Account == "" {
			return nil, fmt.Errorf("%s.keychain: wants both service and account", key)
		}
	case Command:
		if len(source) == 0 || slices.Index(source, "") == 0 {
			return nil, fmt.Errorf("%s.command: names no program", key)
		}
	}
	return sources[0], nil
}

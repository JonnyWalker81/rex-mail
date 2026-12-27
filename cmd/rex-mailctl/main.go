// Command rex-mailctl checks and prepares rex-mail's configuration.
package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"rex-mail/internal/config"
	"rex-mail/internal/term"
)

const usage = `usage:
  rex-mailctl check [--config PATH] [--account NAME] [--search QUERY] [--watch]
  rex-mailctl send --account NAME --draft FILE (--dry-run | --yes) [--config PATH]
  rex-mailctl import aerc [--from PATH] [--out PATH] [--dry-run] [--force]
  rex-mailctl config init [--out PATH]
  rex-mailctl config validate [--config PATH]
  rex-mailctl config path`

// trust is what servers' certificates are checked with, nil for the system's
// roots. Only tests set it.
var trust *tls.Config

func main() {
	err := run(os.Args[1:], os.Stdout, os.Stderr)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "rex-mailctl:", printable(err))
		os.Exit(1)
	}
}

// printable is what err says, without the control characters that a server may
// have put in it. Its lines stay apart.
func printable(err error) string {
	lines := strings.Split(err.Error(), "\n")
	for i, line := range lines {
		lines[i] = term.Clean(line, ' ')
	}
	return strings.Join(lines, "\n")
}

func run(args []string, stdout, stderr io.Writer) error {
	commands := []struct {
		name string
		run  func([]string, io.Writer, io.Writer) error
	}{
		{"check", checkCommand},
		{"send", sendCommand},
		{"import aerc", importAerc},
		{"config init", initConfig},
		{"config validate", validate},
		{"config path", printPath},
	}
	for _, command := range commands {
		words := strings.Fields(command.name)
		if len(args) >= len(words) && strings.Join(args[:len(words)], " ") == command.name {
			return command.run(args[len(words):], stdout, stderr)
		}
	}
	return errors.New(usage)
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	flags := flag.NewFlagSet("rex-mailctl "+name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	return flags
}

// parse parses args, which hold flags only.
func parse(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return nil
}

// configPath is path, or the default one when it is empty.
func configPath(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	return config.DefaultPath()
}

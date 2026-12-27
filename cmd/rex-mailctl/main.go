// Command rex-mailctl checks and prepares rex-mail's configuration.
package main

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"rex-mail/internal/cli"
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
	if err != nil {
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
	cmd := group("rex-mailctl", checkCommand(), sendCommand(), group("import", importCommand()),
		group("config", initCommand(), validateCommand(), pathCommand()))
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	// The words that name a command come first, and nothing between them.
	for cmd.HasSubCommands() {
		i := slices.IndexFunc(cmd.Commands(), func(c *cobra.Command) bool { return len(args) > 0 && c.Name() == args[0] })
		if i < 0 {
			return errors.New(usage)
		}
		cmd, args = cmd.Commands()[i], args[1:]
	}
	if err := cli.Parse(cmd, args, stderr); errors.Is(err, cli.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if extra := cmd.Flags().Args(); len(extra) > 0 {
		return fmt.Errorf("unexpected argument %q", extra[0])
	}
	return cmd.RunE(cmd, nil)
}

// group is a command that only holds others.
func group(name string, commands ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{Use: name}
	cmd.AddCommand(commands...)
	return cmd
}

// configPath is path, or the default one when it is empty.
func configPath(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	return config.DefaultPath()
}

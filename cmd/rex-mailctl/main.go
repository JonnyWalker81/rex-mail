// Command rex-mailctl checks and prepares rex-mail's configuration.
package main

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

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
	// Cobra answers requests for completions under names like these, whatever
	// its options say.
	if len(args) > 0 && strings.HasPrefix(args[0], cobra.ShellCompRequestCmd) {
		return errors.New(usage)
	}
	root := group("rex-mailctl", checkCommand(), sendCommand(), group("import", importCommand()),
		group("config", initCommand(), validateCommand(), pathCommand()))
	root.SetHelpCommand(group("help"))
	root.CompletionOptions.DisableDefaultCmd = true
	root.SilenceErrors, root.SilenceUsage = true, true // main prints them
	root.TraverseChildren = true                       // a flag goes after its command
	root.SetArgs(append([]string{}, args...))          // Cobra takes the program's for nil
	root.SetOut(stdout)
	root.SetErr(stderr)
	var asked error
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		if cmd.Runnable() {
			fmt.Fprint(stderr, cmd.UsageString())
		} else {
			asked = errors.New(usage)
		}
	})
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		if cmd.Runnable() {
			fmt.Fprint(stderr, cmd.UsageString())
		}
		return err
	})
	if err := root.Execute(); err != nil {
		return err
	}
	return asked
}

// group is a command that only holds others. Cobra asks for its help when it is
// run, whatever comes after it.
func group(name string, commands ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{Use: name, Args: cobra.ArbitraryArgs}
	cmd.InitDefaultHelpFlag()
	cmd.AddCommand(commands...)
	return cmd
}

// flagsOnly refuses arguments that are not flags.
func flagsOnly(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unexpected argument %q", args[0])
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

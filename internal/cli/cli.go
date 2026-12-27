// Package cli reads command lines into Cobra commands.
package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// ErrHelp is that the command line asked for help, which was printed.
var ErrHelp = pflag.ErrHelp

// Parse reads the flags in args, up to the first argument that is not one, into
// cmd's. It prints the usage to stderr for a flag that is wrong and for -h and
// --help, which nothing that follows takes back.
//
// It stands in for cmd.Execute, which also answers to words of its own, such as
// "__complete", wherever they are, runs a command whose parent was asked for
// help, and writes to a file that BASH_COMP_DEBUG_FILE names.
func Parse(cmd *cobra.Command, args []string, stderr io.Writer) error {
	flags := cmd.Flags()
	flags.SetInterspersed(false)
	err := refuseTestFlags(flags, args)
	if err == nil {
		err = cmd.ParseFlags(args)
	}
	if err != nil {
		fmt.Fprint(stderr, cmd.UsageString())
	}
	return err
}

// refuseTestFlags fails for flags like -test.v, which pflag passes over in
// silence.
func refuseTestFlags(flags *pflag.FlagSet, args []string) error {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "-" && args[0] != "--" {
		if args[0] == "-h" || args[0] == "--help" {
			return nil
		}
		if strings.HasPrefix(args[0], "-test.") {
			return errors.New("unknown flag: " + args[0])
		}
		f := flags.Lookup(strings.TrimPrefix(args[0], "--"))
		args = args[1:]
		if f != nil && f.NoOptDefVal == "" && len(args) > 0 {
			args = args[1:] // the flag's value
		}
	}
	return nil
}

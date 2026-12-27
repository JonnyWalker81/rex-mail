package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/spf13/cobra"

	"rex-mail/examples"
	"rex-mail/internal/config"
)

func initCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "init", Short: "Write the sample config file", Args: flagsOnly}
	out := cmd.Flags().String("out", "", "file to write (default $XDG_CONFIG_HOME/rex-mail/config.toml)")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error { return initConfig(cmd.OutOrStdout(), *out) }
	return cmd
}

// initConfig writes the sample config file where there is none.
func initConfig(stdout io.Writer, out string) error {
	var err error
	if out, err = configPath(out); err != nil {
		return err
	}
	if err := write(out, examples.Config, false); errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s exists, and config init does not replace it", out)
	} else if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Wrote %s\nEvery account in it is commented out. The file says how to add yours.\n", out)
	return nil
}

func validateCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "validate", Short: "Check the config file", Args: flagsOnly}
	path := cmd.Flags().String("config", "", "config file (default $XDG_CONFIG_HOME/rex-mail/config.toml)")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error { return validate(cmd.OutOrStdout(), *path) }
	return cmd
}

func validate(stdout io.Writer, path string) error {
	var err error
	if path, err = configPath(path); err != nil {
		return err
	}
	data, err := config.Read(path)
	if err != nil {
		return err
	}
	file, accounts, err := config.Parse(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	fmt.Fprintf(stdout, "%s is valid: %d enabled, %d disabled\n", path, len(accounts), len(file.Account)-len(accounts))
	return nil
}

func pathCommand() *cobra.Command {
	return &cobra.Command{Use: "path", Short: "Print where the config file is looked for", Args: flagsOnly,
		RunE: func(cmd *cobra.Command, _ []string) error { return printPath(cmd.OutOrStdout()) }}
}

func printPath(stdout io.Writer) error {
	path, err := config.DefaultPath()
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, path)
	return nil
}

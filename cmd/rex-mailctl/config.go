package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"

	"rex-mail/examples"
	"rex-mail/internal/config"
)

// initConfig writes the sample config file where there is none.
func initConfig(args []string, stdout, stderr io.Writer) error {
	flags := newFlags("config init", stderr)
	out := flags.String("out", "", "file to write (default $XDG_CONFIG_HOME/rex-mail/config.toml)")
	if err := parse(flags, args); err != nil {
		return err
	}
	var err error
	if *out, err = configPath(*out); err != nil {
		return err
	}
	if err := write(*out, examples.Config, false); errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s exists, and config init does not replace it", *out)
	} else if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Wrote %s\nEvery account in it is commented out. The file says how to add yours.\n", *out)
	return nil
}

func validate(args []string, stdout, stderr io.Writer) error {
	flags := newFlags("config validate", stderr)
	path := flags.String("config", "", "config file (default $XDG_CONFIG_HOME/rex-mail/config.toml)")
	if err := parse(flags, args); err != nil {
		return err
	}
	var err error
	if *path, err = configPath(*path); err != nil {
		return err
	}
	data, err := config.Read(*path)
	if err != nil {
		return err
	}
	file, accounts, err := config.Parse(data)
	if err != nil {
		return fmt.Errorf("%s: %w", *path, err)
	}
	fmt.Fprintf(stdout, "%s is valid: %d enabled, %d disabled\n", *path, len(accounts), len(file.Account)-len(accounts))
	return nil
}

func printPath(args []string, stdout, stderr io.Writer) error {
	if err := parse(newFlags("config path", stderr), args); err != nil {
		return err
	}
	path, err := config.DefaultPath()
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, path)
	return nil
}

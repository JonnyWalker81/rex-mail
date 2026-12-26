package main

import (
	"fmt"
	"io"
	"os"

	"rex-mail/internal/config"
)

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
	data, err := os.ReadFile(*path)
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

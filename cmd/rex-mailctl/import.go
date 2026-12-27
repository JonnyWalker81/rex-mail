package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"rex-mail/internal/aercimport"
	"rex-mail/internal/config"
)

func importCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "aerc", Short: "Write the config file from aerc's accounts", Args: flagsOnly}
	flags := cmd.Flags()
	from := flags.String("from", "", "aerc's accounts.conf (default $XDG_CONFIG_HOME/aerc/accounts.conf)")
	out := flags.String("out", "", "config file to write (default $XDG_CONFIG_HOME/rex-mail/config.toml)")
	dryRun := flags.Bool("dry-run", false, "print the config and write nothing")
	force := flags.Bool("force", false, "replace an existing config file")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return importAerc(cmd.OutOrStdout(), cmd.ErrOrStderr(), *from, *out, *dryRun, *force)
	}
	return cmd
}

func importAerc(stdout, stderr io.Writer, from, out string, dryRun, force bool) error {
	if from == "" {
		dir, err := config.Home()
		if err != nil {
			return err
		}
		from = filepath.Join(dir, "aerc", "accounts.conf")
	}
	var err error
	if out, err = configPath(out); err != nil {
		return err
	}
	exists := fmt.Errorf("%s exists; --force replaces it, --dry-run shows what would be written", out)
	if !dryRun && !force {
		if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
			return cmp.Or(err, exists)
		}
	}

	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	file, notes, err := aercimport.Import(data, func(path string) ([]byte, error) {
		return readNamed(filepath.Dir(from), path)
	})
	if err != nil {
		return fmt.Errorf("%s: %w", from, err)
	}
	// With --dry-run stdout is the config alone.
	report := stdout
	if dryRun {
		report = stderr
	}
	if err := summarize(report, file, notes); err != nil {
		return err
	}
	if len(file.Account) == 0 {
		return fmt.Errorf("%s has no account that rex-mail can read", from)
	}
	rendered := aercimport.Render(file, notes)
	_, _, err = config.Parse(rendered)
	noneEnabled := errors.Is(err, config.ErrNoneEnabled)
	if err != nil && !noneEnabled {
		return fmt.Errorf("the converted config is not valid: %w", err)
	}
	if noneEnabled {
		fmt.Fprintln(report, "\nNo account is enabled yet. Finish one before using the file.")
	}
	if dryRun {
		_, err := stdout.Write(rendered)
		return err
	}
	if err := write(out, rendered, force); errors.Is(err, fs.ErrExist) {
		return exists
	} else if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "\nWrote", out)
	return nil
}

// readNamed reads a file that accounts.conf names. A relative path is taken
// from the directory of accounts.conf.
func readNamed(dir, path string) ([]byte, error) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return os.ReadFile(path)
}

func summarize(w io.Writer, file config.File, notes []aercimport.Note) error {
	if len(notes) > 0 {
		fmt.Fprintln(w, "Notes:")
		for _, n := range notes {
			fmt.Fprintln(w, " ", n)
		}
		fmt.Fprintln(w)
	}
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "ACCOUNT\tHOST\tPASSWORD\tFOLDERS\tENABLED")
	for _, e := range file.Account {
		host, password, enabled := "", "none", "yes"
		if e.IMAP != nil {
			host = e.IMAP.Host
		}
		if host == "" && e.Provider == config.Gmail {
			host = "imap.gmail.com"
		}
		switch p := e.Password; {
		case p == nil:
		case p.Keychain != nil:
			password = "keychain"
		case p.Command != nil:
			password = "command"
		default:
			password = "env"
		}
		if e.Enabled != nil && !*e.Enabled {
			enabled = "no"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", e.Name, host, password, folderSummary(e.Folders), enabled)
	}
	return table.Flush()
}

func folderSummary(f *config.FoldersEntry) string {
	if f == nil {
		return "-"
	}
	var parts []string
	add := func(n int, what string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, what))
		}
	}
	add(len(f.Aliases), "aliased")
	add(len(f.Order), "ordered")
	add(len(f.Only), "only")
	add(len(f.Hide), "hidden")
	if r := f.Roles; r != nil {
		n := 0
		for _, name := range []string{r.Archive, r.Trash, r.Drafts, r.Sent, r.Junk} {
			if name != "" {
				n++
			}
		}
		noun := "roles"
		if n == 1 {
			noun = "role"
		}
		add(n, noun)
	}
	return strings.Join(parts, ", ")
}

// write puts data at path, readable by its owner only, all at once. Without
// replace it fails with fs.ErrExist if something is there.
func write(path string, data []byte, replace bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// CreateTemp makes the file with mode 0600.
	temp, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if err := errors.Join(err, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	if replace {
		return os.Rename(temp.Name(), path)
	}
	return os.Link(temp.Name(), path)
}

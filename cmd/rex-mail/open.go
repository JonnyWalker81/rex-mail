package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"rex-mail/internal/remote"
	"rex-mail/internal/ui"
)

const openTimeout = 30 * time.Second

// openLink opens a link on the machine of whoever uses the block, with rex
// open against the server that runs this plugin.
func openLink(block string, cmd ui.OpenLink) ui.Msg {
	return ui.Opened{URL: cmd.URL, Err: rexOpen(block, cmd.URL)}
}

func rexOpen(block, link string) error {
	if !remote.Openable(link) {
		return errors.New("it has an address that is not plainly public, and rex open would forward a port for one on this machine")
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	// The client that owns the block is the one to open it.
	_, err := rexCommand(ctx, []string{"REX_BLOCK=" + block}, "open", link)
	return err
}

// rexCommand runs rex against the server that runs this plugin, and returns
// what it printed.
func rexCommand(ctx context.Context, env []string, args ...string) ([]byte, error) {
	// Without it rex would pick a server, which might not be this one.
	if os.Getenv("REX_SERVER") == "" {
		return nil, errors.New("REX_SERVER is not set, so the block's server is unknown")
	}
	rex, err := rexBinary()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, rex, append([]string{"--autostart=false"}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	var said bytes.Buffer
	cmd.Stderr = &said
	output, err := cmd.Output()
	if text := strings.TrimSpace(said.String()); err != nil && text != "" {
		return nil, fmt.Errorf("%s", strings.TrimPrefix(text, "Error: "))
	}
	return output, err
}

package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"rex-mail/internal/ui"
)

const openTimeout = 30 * time.Second

// openLink opens a link on the machine of whoever uses the block, with rex
// open against the server that runs this plugin.
func openLink(block string, cmd ui.OpenLink) ui.Msg {
	return ui.Opened{URL: cmd.URL, Err: rexOpen(block, cmd.URL)}
}

func rexOpen(block, link string) error {
	if forwardsPort(link) {
		return errors.New("it names this machine, and rex open would forward a port for it")
	}
	// Without it rex would pick a server, which might not be this one.
	if os.Getenv("REX_SERVER") == "" {
		return errors.New("REX_SERVER is not set, so the block's server is unknown")
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "rex", "--autostart=false", "open", link)
	// The client that owns the block is the one to open it.
	cmd.Env = append(os.Environ(), "REX_BLOCK="+block)
	output, err := cmd.CombinedOutput()
	if said := strings.TrimSpace(string(output)); err != nil && said != "" {
		return fmt.Errorf("%s", strings.TrimPrefix(said, "Error: "))
	}
	return err
}

// forwardsPort reports whether link, or an address in its query, is on the
// machine itself. rex open forwards such a port to the client, which a mail
// must not be able to ask for.
func forwardsPort(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return true
	}
	addresses := []*url.URL{u}
	for _, values := range u.Query() {
		for _, value := range values {
			if inner, err := url.Parse(value); err == nil {
				addresses = append(addresses, inner)
			}
		}
	}
	for _, a := range addresses {
		host := strings.TrimSuffix(strings.ToLower(a.Hostname()), ".")
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return true
		}
		if ip, err := netip.ParseAddr(host); err == nil && (ip.Unmap().IsLoopback() || ip.IsUnspecified()) {
			return true
		}
	}
	return false
}

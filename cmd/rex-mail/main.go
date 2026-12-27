// Command rex-mail is a Rex block plugin. Rex starts it itself; see
// scripts/dev-server.sh for an isolated server that does so. Its flags print
// the version and the accounts.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"

	"rex-mail/internal/rexplugin"
)

const version = "0.1.0"

func main() {
	if done, status := command(os.Args[1:], os.Stdout, os.Stderr); done {
		os.Exit(status)
	}
	pipes := os.Getenv("REX_PLUGIN_PIPES")
	if pipes == "" {
		fmt.Fprintln(os.Stderr, unstarted)
		os.Exit(1)
	}
	// The server writes each stderr line into its own log.
	logger := log.New(os.Stderr, "", 0)
	in, out, err := controlPipes(pipes)
	if err != nil {
		logger.Fatal(err)
	}
	shared := &connections{}
	shared.inboxes.mark, shared.inboxes.log = markTab, logger
	shared.outbox.launch, shared.outbox.log = launchEditor, logger
	plugin := rexplugin.Plugin{
		Version:  version,
		Creators: creators(),
		NewBlock: func(info rexplugin.BlockInfo) rexplugin.App {
			return newApp(info, newMailBackend(shared, info.Settings, info.Options), logger)
		},
		Log: logger,
	}
	if err := plugin.Run(in, out); err != nil {
		logger.Fatal(err)
	}
}

func creators() []rexplugin.Creator {
	return []rexplugin.Creator{{
		Name:        "dev.rexmail",
		Title:       "Rex Mail",
		Description: "Email in a Rex block.",
		API:         &rexplugin.API{Methods: methods()},
		Flavors: []rexplugin.Flavor{{
			Name:        "inbox",
			Title:       "Inbox",
			Description: "The mail inbox.",
			UI:          []string{"terminal"},
			Methods:     slices.Sorted(maps.Keys(methods())),
			OptionsSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"account":{"type":"string","description":"Name of the account to show, from the config file. The first one when omitted."},` +
				`"message":{"type":"object","description":"A message to open, as rex-mail --list-unread names it.",` + placeProperties + `},` +
				`"view":{"enum":["list","reader","picture","source"],"description":"How to show the message. reader when omitted."},` +
				`"only":{"type":"boolean","description":"Show the message and nothing else, as pop-out does, and mark nothing read."}},"additionalProperties":false}`),
		}},
	}}
}

// controlPipes opens the two file descriptors named by REX_PLUGIN_PIPES, which
// is "<read>,<write>".
func controlPipes(value string) (in, out *os.File, err error) {
	var r, w uint
	if _, err := fmt.Sscanf(value, "%d,%d", &r, &w); err != nil {
		return nil, nil, fmt.Errorf("REX_PLUGIN_PIPES is %q, not two file descriptors", value)
	}
	return os.NewFile(uintptr(r), "rex-control-in"), os.NewFile(uintptr(w), "rex-control-out"), nil
}

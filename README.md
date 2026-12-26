# rex-mail

An email client for Rex, built as a block plugin. So far it is a spike: one
block, `dev.rexmail.inbox`, that draws a placeholder screen and a test picture.

## Development

The flake holds every dev dependency. Rex itself comes from your machine.
Developed against Rex 1.1.0-preview.2 (API revision 64) on macOS arm64.

```sh
nix develop --command make build
nix develop --command make test
nix develop --command make dev    # isolated Rex server that loads the plugin
```

`make dev` runs a second Rex server with its own HOME, config, state and sockets
under `.dev/`, so it leaves your own server alone. Stop it with Ctrl+C. Set
`REXMAIL_DEV_DIR` to put those files elsewhere; keep the path short, because
Unix socket paths are limited.

With `make dev` running, from the repo in another terminal:

```sh
r() { rex -S "unix://$PWD/.dev/rex.sock" --autostart=false "$@"; }
r whoami                      # check that this is the dev server
r new probe                   # a session to put the block in
r block ls                    # note the terminal's ID
r block new -b TERMINAL_ID dev.rexmail.inbox
r block ls                    # note the inbox's ID
r block call -b INBOX_ID resize '{"columns":80,"rows":24}'
r capture -b INBOX_ID --trim
```

The `resize` is needed because no app is attached: Rex opens a block's terminal
only once it has a size.

## The plugin protocol

Rex does not document it. `internal/rexplugin` holds what was read off a live
server, and its `testdata` holds that server's messages.

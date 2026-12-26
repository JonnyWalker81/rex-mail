# rex-mail

An email client for Rex, built as a block plugin. Work in progress.

## Development

The flake holds every dev dependency. Rex itself comes from your machine.

```sh
nix develop --command make build
nix develop --command make test
nix develop --command make dev    # isolated Rex server that loads the plugin
```

`make dev` runs a second Rex server with its own HOME, config, state and socket
under `.dev/`. It prints the socket address. Set `REXMAIL_DEV_DIR` to put those
files elsewhere. Stop it with Ctrl+C.

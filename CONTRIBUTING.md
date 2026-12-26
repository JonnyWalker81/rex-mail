# Contributing

## Never commit real mail or secrets

This repository is public. Everything you put in a commit, an issue or a pull
request can be read by anyone and is hard to take back.

- Test fixtures and bug reports use made-up mail only, with `example.com`,
  `example.org` or `example.net` addresses.
- Do not paste or commit a real message, not even with names blanked out.
  Headers, links and tracking pixels identify people. Write a new message that
  shows the same problem.
- Do not paste or commit a password, a token or your config file.

If a secret does get into a commit, revoke it first. Removing the commit does
not make it secret again.

To report a security problem, see [SECURITY.md](SECURITY.md) and do not open an
issue.

## Set up

The flake holds every dev dependency. Rex itself comes from your machine.

```sh
nix develop --command make check  # build, test, lint and secret scan
```

`make build`, `make test`, `make lint` and `make secrets` run one part each.
Run `make check` before you open a pull request. The browser tests are skipped
when no Chrome or Chromium is found.

## Try your change in Rex

```sh
nix develop --command make dev
```

This runs a second Rex server, apart from your own, against an in-memory IMAP
server with made-up mail. [README.md](README.md#development) shows how to drive
it. Do not point it at a real account.

## Commits and pull requests

Commit subjects follow [Conventional Commits](https://www.conventionalcommits.org):
`type(scope): subject`, such as `fix(imap): hide messages marked deleted`. The
types in use are `feat`, `fix`, `docs`, `test`, `refactor`, `ci` and `chore`.
Keep one change to a commit, and say in the body why it is needed.

Add a test for what a user can see change, update the docs, and add a line to
[CHANGELOG.md](CHANGELOG.md) if a user would notice.

## Add a rendering fixture

1. Write a made-up message to `internal/render/testdata/NAME.eml`. Keep only the
   headers and parts that the problem needs.
2. Write its text view, at 40 and at 80 columns:

   ```sh
   nix develop --command go test ./internal/render -update
   ```

3. Read `git diff` and the new files in `internal/render/testdata/golden`. What
   they hold is what the tests will expect from now on.

## Capture the Rex protocol

The messages in `internal/rexplugin/testdata` came from a throwaway server.
To capture from a newer Rex, run the dev server with the capturing stand-in,
then open a mail block in it as the README shows:

```sh
REXMAIL_DEV_BIN=$PWD/scripts/capture-plugin.sh nix develop --command make dev
```

What the server sends is appended to `.dev/capture.jsonl`. It holds what the
server sends on the control pipe, not what the plugin answers. Before you copy
any line into `testdata`:

- Replace every `token` with `AAAAAAAAAAAAAAAAAAAAAA`, which still decodes to
  16 bytes.
- Replace the paths in `state_dir`, `scratch_dir`, `data_endpoint` and
  `settings` with ones under `/tmp/rexmail`. Yours may hold your user name.
- Replace `host_id` with a made-up UUID.
- Read every line for names, addresses and titles of your own.

Then run `make secrets`. Record what you learned in
[docs/protocol.md](docs/protocol.md).

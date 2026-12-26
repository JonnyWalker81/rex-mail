# rex-mail

An email client for Rex, built as a block plugin. The `dev.rexmail.inbox` block
shows folders, a message list and a reader. The mail in it is made up; there is
no mail backend yet.

## Keys and mouse

| Input | Does |
| --- | --- |
| `j` `k`, arrows | move the selection, or scroll the message |
| `g` `G`, Home, End | go to the top or bottom |
| `ctrl+d` `ctrl+u` | half a page |
| Enter | open |
| `h` `l`, arrows, Tab | change pane |
| `q`, Esc | back |
| `?` | help |
| click | select; click the selection again to open it |
| wheel | scroll the pane under the pointer |

Below 100 columns one pane shows at a time, and clicking its title goes back.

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
r send-key -b INBOX_ID j enter
r capture -b INBOX_ID --trim
```

The `resize` is needed because no app is attached: Rex opens a block's terminal
only once it has a size.

### Checking an account

rex-mail reads `$XDG_CONFIG_HOME/rex-mail/accounts.toml`
(`~/.config/rex-mail/accounts.toml` when that is unset):

```toml
[[account]]
name = "personal"
provider = "gmail"    # host imap.gmail.com, port 993
email = "you@example.com"
password-cmd = "security find-generic-password -s rex-mail -a you@example.com -w"

[[account]]
name = "work"
email = "you@example.org"
host = "imap.example.org"
password-cmd = "pass show mail/example.org"
```

The password is the first line `password-cmd` prints. Gmail needs an
[app password](https://myaccount.google.com/apppasswords), which requires
2-Step Verification. To put it in the macOS keychain, run this and paste it at
the prompt:

```sh
security add-generic-password -s rex-mail -a you@example.com -w
```

Optional keys: `port` (default 993), `username` (default `email`), `security`
(`tls` by default, or `starttls`, which usually also needs `port = 143`;
`insecure` works for localhost only) and `folders`, a list that limits the
folders shown.

Then sign in and print the folders and the ten newest inbox subjects. This
changes nothing on the server:

```sh
nix develop --command go run ./cmd/rex-mail-check
```

`-account NAME` checks one account and `-config PATH` reads another file.

## The plugin protocol

Rex does not document it. `internal/rexplugin` holds what was read off a live
server, and its `testdata` holds that server's messages.

## Rendering mail

`internal/render` turns a raw message into styled lines of text. To see what it
makes of a saved message:

```sh
nix develop --command go run ./internal/render/cmd/emlview file.eml 80
```

`-light` assumes a light terminal and `-plain` prints no styles. The golden files
in `internal/render/testdata/golden` hold the text view of each fixture; after a
change, rewrite them with `go test ./internal/render -update` and read the diff.

The other view is a picture of the email, drawn by a Chromium-family browser run
headless: Google Chrome or Chromium from `/Applications` or `PATH`, or the one
that `REXMAIL_BROWSER` names. The flake does not provide one. Unless remote
content is allowed, the page is given a content security policy that loads only
what the message carries, and the browser a proxy that leads nowhere. It runs no
scripts and reads no local files.

```sh
nix develop --command go run ./internal/render/cmd/emlview -png shot.png file.eml
```

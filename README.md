# rex-mail

An email client for Rex, built as a block plugin. The `dev.rexmail.inbox` block
shows the folders, a message list and a reader of an IMAP account. It does not compose mail.

The reader shows a message's From, To, Cc, Date and Subject, then its HTML as
styled text, or its plain text when it has no HTML, with quotes, lists and
tables kept. Images that the message carries are drawn in place with the Kitty
graphics protocol. Attachments are named at the end and not opened.

The reader has two more views, and keeps the one you chose as you move between
messages. `v` shows the HTML as a picture, drawn by a headless browser at the
width of the pane (see [Rendering mail](#rendering-mail) for which). A message
with no HTML has none, and without a browser the reader says what to install and
stays with the text. `S` shows the message as it arrived, headers and MIME
parts, up to 256 KB.

Nothing is loaded from the web unless you press `i`, and then only for the
message that is open. That tells the sender you opened it. rex-mail connects to
public addresses only: never to the server machine, a network that machine is
on, a private, link-local or carrier-grade NAT range (which is Tailscale's), or
a redirect to any of those. It loads at most 50 images of 5 MB each in the text
view, and 25 MB in all. In the picture, the browser loads styles and fonts too,
through a proxy in rex-mail that applies the same rule.

## Keys and mouse

| Input | Does |
| --- | --- |
| `j` `k`, arrows | move the selection, or scroll the message |
| `g` `G`, Home, End | go to the top or bottom |
| `ctrl+d` `ctrl+u` | half a page |
| Enter | open |
| `h` `l`, arrows, Tab | change pane |
| Tab, Shift+Tab | in a message with links, move between them |
| Enter, `o` | open the focused link |
| `y` | copy the focused link |
| `v` | in the reader, switch between the text and the picture |
| `V` `S` | in the reader, show the source, and leave it |
| `i` | in the reader, load the message's remote images |
| `q`, Esc | back |
| `u` | mark read or unread |
| `s` | flag or unflag |
| `e` | archive |
| `d`, `#` | delete, to the Trash folder |
| `m` | move: type to filter the folders, Enter to move |
| `r` | reload |
| `?` | help |
| click | select; click the selection again, or a link, to open it |
| wheel | scroll the pane under the pointer |

Opening a message marks it read. The keys that change mail act on the selected
message, or on the one being read when the reader is focused. A change shows at
once and is undone if the server refuses it. Archive goes to the folder that the
server marks for archiving, or to All Mail on Gmail. rex-mail never deletes for
good: without a Trash folder, or in it, `d` only says so. If the account's
`folders` list leaves out the archive or Trash folder, those keys cannot use it.

The bottom line shows where the focused link goes. A link opens through `rex
open`, on the machine of the Rex client that owns the block, and is copied to
its clipboard with OSC 52. rex-mail refuses to open an address on the server
machine, such as `http://localhost/`, because `rex open` would forward its port
to the client.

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

The same script starts `rex-mail-devimap`, an IMAP server on localhost that
holds made-up mail in memory, and writes `.dev/accounts.toml` for it. That file
has the account `dev`, and `wrong-password`, which the server turns away.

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

## Accounts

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

The password is the first line `password-cmd` prints. The command runs with the
environment of the Rex server, whose `PATH` may be shorter than your shell's. Gmail needs an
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

### Loading the plugin in Rex

Build the plugin and add it to Rex's `init.lua`:

```lua
rex.plugin({
  name = "rexmail",
  command = { "/path/to/rex-mail" },
  -- Only for a file somewhere else than above. The path must be absolute.
  settings = { config = "/path/to/accounts.toml" },
})
```

A block shows the first account of the file, or the one its option names:

```sh
rex block new dev.rexmail.inbox '{"account":"work"}'
```

The file is read when a block loads its folders, so `r` picks up a correction.

### Checking an account

Sign in and print the folders and the ten newest inbox subjects. This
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
what the message carries, and the browser a proxy that leads nowhere. When it
is, the proxy is one that `internal/remote` runs. The browser runs no scripts and
reads no local files.

```sh
nix develop --command go run ./internal/render/cmd/emlview -png shot.png file.eml
```

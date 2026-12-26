# rex-mail

An email client for [Rex](https://www.superlogical.com/rex), built as a block
plugin. It reads an IMAP account, Gmail included, in a Rex block: folders, a
message list and a reader.

## What this first version does

- Lists folders with unread counts, and the messages in them, newest first.
- Previews the selected message beside the list, and marks it read after a
  second on screen. Opening it with Enter marks it at once.
- Shows HTML mail as styled text with inline images, or as a picture drawn by a
  headless browser. It can show the source too.
- Triage: read or unread, flag, archive, delete to Trash, move.
- Searches the folder on screen.
- Updates the folder on screen as mail arrives or changes, and puts the inbox's
  unread count in the block's title.

## What it does not do

- Write mail: no compose, reply or forward.
- Save or open attachments. It only names them.
- Group messages into threads.
- Sign in with OAuth. It uses a password, which for Gmail is an app password.
- Search more than one folder at a time.
- Watch folders that are not on screen. The inbox's count in the title follows
  new mail while the inbox is the folder on screen, and otherwise changes when
  the folders are loaded again.
- Notify, or keep mail for reading offline.
- Delete for good.

## Requirements

- Rex 1.1.0-preview.2, or a later build that still has this block plugin
  protocol, which Rex does not document (see [docs/protocol.md](docs/protocol.md)).
- Nix with flakes, or Go 1.27 or later.
- For the picture view only: Google Chrome, Chromium or another browser of that
  family.

It has been run on macOS on Apple silicon. The flake also names Linux systems,
which are untested.

## Install

From a checkout of this repository:

```sh
nix build            # leaves ./result/bin/rex-mail
nix profile install  # or put rex-mail on your PATH
```

Without Nix, `CGO_ENABLED=0 go build -o bin/rex-mail ./cmd/rex-mail`. The
checking tool is `./cmd/rex-mail-check`.

With home-manager, take the package from this flake and link the Lua module
beside Rex's `init.lua`:

```nix
# flake.nix: inputs.rex-mail.url = "git+file:///path/to/rex-mail";
{ inputs, pkgs, ... }:
let
  rex-mail = inputs.rex-mail.packages.${pkgs.stdenv.hostPlatform.system}.default;
in
{
  home.packages = [ rex-mail ];
  xdg.configFile."rex/rexmail.lua".source = "${rex-mail}/share/rex-mail/rexmail.lua";
}
```

## Accounts

rex-mail reads `$XDG_CONFIG_HOME/rex-mail/accounts.toml`
(`~/.config/rex-mail/accounts.toml` when that is unset):

```toml
[[account]]
name = "personal"
provider = "gmail"    # host imap.gmail.com, port 993
email = "you@example.com"
password-cmd = "/usr/bin/security find-generic-password -s rex-mail -a you@example.com -w"

[[account]]
name = "work"
email = "you@example.org"
host = "imap.example.org"
password-cmd = "pass show mail/example.org"
```

| Key | Meaning |
| --- | --- |
| `name` | required; what the account is called |
| `email` | required |
| `password-cmd` | required; a shell command whose first line of output is the password |
| `provider` | `gmail` sets the host |
| `host` | the IMAP server; required without `provider` |
| `port` | default 993 |
| `username` | default `email` |
| `security` | `tls` (default), `starttls` (usually with `port = 143`), or `insecure`, which works for localhost only |
| `folders` | a list that limits the folders shown. Leave out the archive or Trash folder and `e` or `d` cannot use it |

`password-cmd` runs with the environment of the Rex server, whose `PATH` may be
much shorter than your shell's. Use absolute paths if it cannot find a program.

### A Gmail app password

1. Turn on 2-Step Verification for the Google account.
2. Create a password at <https://myaccount.google.com/apppasswords>. A Google
   Workspace administrator can have turned app passwords off.
3. Put it in the macOS keychain. This asks for it at a prompt, so it stays out
   of your shell history:

   ```sh
   security add-generic-password -s rex-mail -a you@example.com -w
   ```

Or keep it in [pass](https://www.passwordstore.org/) with
`pass insert mail/example.com`, and set
`password-cmd = "pass show mail/example.com"`.

## Set up Rex

Put `lua/rexmail.lua` next to your `init.lua`, by copying or linking it, and add:

```lua
require("rexmail").setup{
  bin = "/absolute/path/to/rex-mail",
  -- config = "/absolute/path/to/accounts.toml",
  -- account = "work",
  -- keys = { open = "alt+m", float = "alt+shift+m" },
}
```

Then run `rex config check`, `rex config reload`, and `rex whoami`, which should
list the plugin as running.

`setup` declares the plugin and adds these actions, which the command palette
lists under Mail:

| Action | Name in `keys` | Does |
| --- | --- | --- |
| `rexmail_open` | `open` | focuses a mail block of the session, or opens one in a new tab |
| `rexmail_tab` | `tab` | opens one in a new tab |
| `rexmail_split` | `split` | opens one beside the focused pane |
| `rexmail_float` | `float` | opens one in a floating layer |
| `rexmail_account` | `account` | asks which account, and opens it in a new tab |

No key is bound unless `keys` names it. `alt+m`, `alt+shift+m` and
`cmd+shift+m` are suggestions; see that they are free with `rex keymap`.
`rexmail_open` focuses a mail block whichever account it shows.

Rex for Mac runs actions from the configuration on the Mac. A block runs on the
server that holds its session, so for a session on another host, that host needs
rex-mail, an accounts file and the plugin declared too.

Without the module, declare the plugin yourself and create blocks by hand:

```lua
rex.plugin({ name = "rexmail", command = { "/absolute/path/to/rex-mail" } })
```

```sh
rex block new dev.rexmail.inbox '{"account":"work"}'
```

## Keys and mouse

<!-- keys -->
| Key | Does |
| --- | --- |
| `j k ↓ ↑  g G` | move, scroll, top, end |
| `ctrl+d ctrl+u` | half a page |
| `enter` | open |
| `h l ← →  tab` | change pane |
| `/` | search the folder |
| `tab` | next link in a message |
| `enter o  y` | open the link, copy it |
| `v  S  i` | picture, source, images |
| `q esc` | back |
| `u` | read or unread |
| `s` | flag or unflag |
| `e` | archive |
| `d #` | delete to Trash |
| `m` | move to a folder |
| `r` | reload |
| `click` | select or open |
| `wheel` | scroll under the pointer |
| `?` | show or close this help |
<!-- /keys -->

- In the message list, `q` or Esc leaves search results for the folder.
- While typing a search: Enter runs it, Esc cancels, the arrows move, `ctrl+u`
  deletes back to the start, and paste works. An empty line shows the folder.
- While choosing a folder to move to: type to filter, the arrows or `ctrl+n` and
  `ctrl+p` choose, Enter moves, Esc cancels.
- In a message with links, Tab and Shift+Tab move between them, so change pane
  with `h` and `l`.
- A click on the selection, or on a link, opens it.

A search is words and quoted phrases, and `from:`, `to:`, `subject:`,
`since:2026-01-31`, `before:`, `is:unread`, `is:flagged` and `has:attachment`.
All of them must match. On Gmail, words are matched by Gmail's own search.

## Reading and triage

Where the panes are side by side, moving the selection shows the message below
the list after a moment, and a second later marks it read. That includes the
newest message, which is selected when the block opens. Mark one unread with `u`
and it stays so while it is selected. Below 100 columns one pane shows at a
time, there is no preview, and clicking a pane's title goes back.

Triage keys act on the selected message, or on the one in the reader when the
reader has the keys. A change shows at once and is undone if the server refuses
it. Archive goes to the folder that the server marks for archiving, or to All
Mail on Gmail. Delete goes to Trash; in Trash, or without one, `d` only says so.

The list's first line says `live` while the folder follows the server,
`reconnecting…` while it does not, and `off` if the server refused; `r` tries
again. After sleep or a change of network it can take up to two minutes.

A link opens through `rex open`, on the machine of the Rex client that owns the
block, and is copied with OSC 52. rex-mail refuses to open an address on the
server machine, such as `http://localhost/`, because `rex open` would forward
its port to the client.

## Privacy

Nothing is loaded from the web unless you press `i`, and then only for the
message that is open. That tells the sender you opened it. rex-mail connects to
public addresses only: never to the server machine, a network that machine is
on, a private, link-local or carrier-grade NAT range (which is Tailscale's), or
a redirect to any of those. It loads at most 50 images of 5 MB each in the text
view, and 25 MB in all.

The picture view runs a headless browser on the machine of the Rex server, with
scripts off and no access to local files. Until you press `i`, the page may load
only what the message carries, and the browser is given a proxy that leads
nowhere. After `i`, it loads styles, fonts and images through a proxy in
rex-mail that applies the rule above. The browser is the one in
`REXMAIL_BROWSER`, or Chrome or Chromium from `/Applications` or `PATH`.

Previewing a message only fetches it from your mail server. Marking it read is
visible to your other mail clients.

`--list-accounts` prints names and addresses and runs no `password-cmd`.

## Troubleshooting

**The plugin is not listed.** `rex config check` shows whether `init.lua` loads
and names the plugin. `rex whoami` shows whether it runs, and `rex server logs`
what it wrote. After a change, `rex config reload`.

**The server's paths are long.** Rex puts a plugin's socket under its runtime
directory, and macOS limits a socket path to 103 bytes. Past that the plugin is
left out. Set a short `REX_RUNTIME_DIR`.

**Sign-in failed.** Run the `password-cmd` yourself; its first line must be the
password. For Gmail it must be an app password, not the account's. Then press
`r`; the accounts file is read again.

**No picture.** The reader says why. Install Chrome or Chromium, or set
`REXMAIL_BROWSER` in the environment of the Rex server.

**Checking an account** without Rex signs in and prints the folders and the ten
newest subjects of the inbox, and changes nothing:

```sh
./result/bin/rex-mail-check   # after nix build
```

`-account NAME` checks one account, `-config PATH` reads another file,
`--search 'from:ada is:unread'` searches the inbox, and `--watch` reports
changes until Ctrl+C.

## Development

The flake holds every dev dependency. Rex itself comes from your machine.

```sh
nix develop --command make build
nix develop --command make test
nix develop --command make dev    # isolated Rex server that loads the plugin
```

`make dev` runs a second Rex server with its own HOME, config, state and sockets
under `.dev/`, so it leaves your own server alone. Stop it with Ctrl+C. Set
`REXMAIL_DEV_DIR` to put those files elsewhere, and keep the path short.

The same script starts `rex-mail-devimap`, an IMAP server on localhost that
holds made-up mail in memory, and writes `.dev/accounts.toml` for it. That file
has the account `dev`, and `wrong-password`, which the server turns away.

With `make dev` running, from the repo in another terminal:

```sh
r() { rex -S "unix://$PWD/.dev/rex.sock" --autostart=false "$@"; }
r new probe                   # a session to put the block in
r do rexmail_tab -s probe
r block ls -s probe           # note the inbox's ID
r block call -b INBOX_ID resize '{"columns":110,"rows":24}'
r capture -b INBOX_ID --trim
r send-key -b INBOX_ID j enter
r capture -b INBOX_ID --trim
```

The `resize` is needed because no app is attached: Rex opens a block's terminal
only once it has a size.

The plugin protocol is in `internal/rexplugin`, whose `testdata` holds a
server's messages, and in [docs/protocol.md](docs/protocol.md).

`internal/render` turns a raw message into styled lines of text. To see what it
makes of a saved message:

```sh
nix develop --command go run ./internal/render/cmd/emlview file.eml 80
```

`-light` assumes a light terminal, `-plain` prints no styles and `-png shot.png`
draws the picture view. The golden files in `internal/render/testdata/golden`
hold the text view of each fixture; after a change, rewrite them with
`go test ./internal/render -update` and read the diff.

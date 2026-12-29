# rex-mail

[![CI](https://github.com/JonnyWalker81/rex-mail/actions/workflows/ci.yml/badge.svg)](https://github.com/JonnyWalker81/rex-mail/actions/workflows/ci.yml)

An email client for [Rex](https://www.superlogical.com/rex), built as a block
plugin. It reads an IMAP account, Gmail included, in a Rex block: folders, a
message list and a reader, and writes new messages, replies and forwards.

![Moving through an inbox, then opening an HTML newsletter as text and, with v, as a picture](docs/demo.gif)

**Status:** early software. It is tested with Rex 1.1.0-preview.2 on macOS. It
is built on Rex's block plugin protocol, which Rex does not document and may
change. See the [changelog](CHANGELOG.md), [contributing](CONTRIBUTING.md) and
the [security policy](SECURITY.md).

## What this first version does

- Lists folders with unread counts, and the messages in them, newest first.
- Previews the selected message beside the list, and marks a message read as
  soon as you select it.
- Shows HTML mail as styled text with inline images, or as a picture drawn by a
  headless browser. It can show the source too.
- Opens and copies links from the text and from the picture: click one, or move
  between them with Tab. The last line says where the chosen link goes.
- Labels the links on screen when you press `f`, as Vimium does in a browser.
  Type a label to open its link, or press `y` first to copy one instead.
- Warns of a link whose words name another address than the one it goes to. A
  label only chooses such a link, and the last line shows its real address before
  Enter opens it. See [Keys and mouse](#keys-and-mouse).
- Triage: read or unread, flag, archive, delete to Trash, move.
- Searches the folder on screen.
- Writes new messages, replies and forwards in your editor, and sends them only
  after you have reviewed them. See [Writing mail](#writing-mail).
- Sends a draft from a file with `rex-mailctl send`.
- Updates the folder on screen as mail arrives or changes.
- Watches the inbox of every account. New mail marks the mail tab unread in the
  Rex app, without a sound or a notification. The block's title counts the
  unread mail of all accounts. See [New mail](docs/config.md#new-mail).
- Opens a message in a tab or floating layer of its own.
- Hands a message to a command of yours, such as a coding agent, in a split
  beside the block. It is off until you configure it. See
  [Handoff](docs/config.md#handoff).
- Lists the unread mail of every account in the command palette, and opens the
  one you choose.
- Pauses that mark for a while when you want quiet. See
  [Pausing the mark](docs/config.md#pausing-the-mark).

## What it does not do

- Write HTML mail, add signatures or templates, sign or encrypt, send later, or
  keep an address book.
- Save or open attachments. It only names them.
- Group messages into threads.
- Sign in with OAuth. It uses a password, which for Gmail is an app password.
- Search more than one folder at a time.
- Watch folders that are not on screen, apart from the inboxes.
- Show desktop notifications, or keep mail for reading offline.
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

With Nix, straight from GitHub:

```sh
nix profile install github:JonnyWalker81/rex-mail  # put them on your PATH
```

Or from a checkout of this repository:

```sh
nix build            # leaves rex-mail and rex-mailctl in ./result/bin
nix profile install  # or put them on your PATH
```

Without Nix, `CGO_ENABLED=0 go build -o bin/rex-mail ./cmd/rex-mail`. The
account tool is `./cmd/rex-mailctl`.

With home-manager, take the package from this flake and link the Lua module
beside Rex's `init.lua`:

```nix
# flake.nix: inputs.rex-mail.url = "github:JonnyWalker81/rex-mail";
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

rex-mail reads `$XDG_CONFIG_HOME/rex-mail/config.toml`
(`~/.config/rex-mail/config.toml` when that is unset). The file names where each
password is kept; rex-mail has no key for the password itself.
[docs/config.md](docs/config.md) is the full reference, and covers the Home
Manager module.

The commands below are `./result/bin/rex-mailctl` after `nix build`.

**If you use aerc**, import its accounts. The first command prints the result and
writes nothing. The second writes the file.

```sh
rex-mailctl import aerc --dry-run
rex-mailctl import aerc
```

Read the notes that the import prints: an account that it cannot carry over is
left out or written disabled.

**Otherwise**, start from the sample. This writes
[examples/config.toml](examples/config.toml), with every account commented out,
and never replaces a file:

```sh
rex-mailctl config init
```

A finished file looks like this:

```toml
version = 1

[[account]]
name = "personal"
provider = "gmail"
email = "you@example.com"
password.keychain = { service = "rex-mail", account = "you@example.com" }

[[account]]
name = "work"
email = "you@example.org"
imap = { host = "imap.example.org" }
password.command = ["pass", "show", "mail/work"]
```

For Gmail, turn on 2-Step Verification, create an
[app password](https://myaccount.google.com/apppasswords) and store it in the
macOS keychain. This asks for it at a prompt, so it stays out of your shell
history:

```sh
security add-generic-password -s rex-mail -a you@example.com -w
```

Then `rex-mailctl check` signs in to each account and prints the folders and the
ten newest subjects of the inbox. It changes nothing on the server.
`--account NAME` checks one account, `--config PATH` reads another file,
`--search 'from:ada is:unread'` searches the inbox, and `--watch` reports
changes until Ctrl+C. For an account with an `smtp` table it also signs in to the
SMTP server, and sends nothing.

## Send from the command line

An account with an [`smtp` table](docs/config.md) can send. Write the draft in a
file: header lines, a blank line and the text.

```text
From: Your Name <you@example.org>
To: Ada <ada@example.org>
Cc:
Bcc:
Subject: Lunch
Attach: /home/you/menu.pdf

Noon on Friday?
```

```sh
rex-mailctl send --account work --draft lunch.txt --dry-run  # send nothing
rex-mailctl send --account work --draft lunch.txt --yes      # send
```

Both print everyone the message would go to, and `--dry-run` the whole message
too. Without `--yes` nothing is sent. After sending, a copy goes to the Sent
folder, except on Gmail, which files its own. If the command says the message was
sent and not saved, or that the server did not say whether it took it, do not
simply run it again: that may send it twice.

Mail is sent as UTF-8 plain text, `format=flowed`. Addresses must be ASCII.

## Set up Rex

Put `lua/rexmail.lua` next to your `init.lua`, by copying or linking it, and add:

```lua
require("rexmail").setup{
  bin = "/absolute/path/to/rex-mail",
  -- config = "/absolute/path/to/config.toml",
  -- account = "work",
  -- keys = { open = "alt+m", float = "alt+shift+m" },
  -- mode = "alt+cmd+m",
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
| `rexmail_unread` | `unread` | lists the unread mail of every inbox, and shows the one chosen |
| `rexmail_popout_tab` | `popout_tab` | opens the focused mail block's message in its own tab, as `t` does |
| `rexmail_popout_float` | `popout_float` | the same in a floating layer, as `f` in the list does |
| `rexmail_handoff` | `handoff` | runs your `[handoff]` command beside the focused mail block, on its message, as `A` does |
| `rexmail_reply` | `reply` | asks for a short reply to the focused mail block's message, and sends it |
| `rexmail_pause` | `pause` | pauses the new-mail mark for 30 minutes, an hour or until tomorrow, or resumes it |

No key is bound unless `keys` names it. `alt+m`, `alt+shift+m` and
`cmd+shift+m` are suggestions; see that they are free with `rex keymap`.
`rexmail_open` focuses a mail block whichever account it shows.

`mode` takes one key and needs no other. That key enters the Rex
[key mode](https://www.superlogical.com/rex/docs/customize/key-modes) `mail`,
where one letter runs one action and leaves the mode:

| Key | Action |
| --- | --- |
| `o` | `rexmail_open` |
| `t` | `rexmail_tab` |
| `s` | `rexmail_split` |
| `f` | `rexmail_float` |
| `a` | `rexmail_account` |
| `u` | `rexmail_unread` |
| `p` | `rexmail_pause` |
| `r` | `rexmail_reply` |
| `esc` | leave the mode |

Other keys do nothing while the mode is on. `keys` works beside it.

Rex for Mac runs actions from the configuration on the Mac. A block runs on the
server that holds its session, so for a session on another host, that host needs
rex-mail, a config file and the plugin declared too.

Without the module, declare the plugin yourself and create blocks by hand:

```lua
rex.plugin({ name = "rexmail", command = { "/absolute/path/to/rex-mail" } })
```

```sh
rex block new dev.rexmail.inbox '{"account":"work"}'
```

A block takes four options. `account` names the account to start on. `message`
names a message to open, as `rex-mail --list-unread --json` does, with
`account`, `folder`, `uidvalidity` and `uid`. `view` is `reader`, `list`,
`picture` or `source`, for that message. `only`, when true, makes a block of
that message and nothing else, as [pop-out](#one-message-in-its-own-block) does,
and marks nothing read. The method
`dev.rexmail.goto` takes the same names and shows a message in a block that is
open. Both count as choosing the message, which marks it read.

## Keys and mouse

<!-- keys -->
| Key | Does |
| --- | --- |
| `j k ↓ ↑  g G` | move, scroll, top, end |
| `ctrl+f/b d/u` | a page, half a page |
| `enter` | open |
| `h l ← →  tab` | change pane |
| `/` | search the folder |
| `tab  f` | next link, label links |
| `enter o  y` | open the link, copy it |
| `v  S  i` | picture, source, images |
| `q esc` | back |
| `u  s` | read or unread, flag or not |
| `e  d #` | archive, delete to Trash |
| `m` | move to a folder |
| `a  ] [` | accounts: pick, next, back |
| `t  f  A` | tab, float in list, agent |
| `c  r  R  F` | new, reply, all, forward |
| `O  z` | outbox, take back a send |
| `click  wheel` | select or open, scroll |
| `ctrl+r  ?` | reload, close this help |
<!-- /keys -->

- As in vim, `ctrl+f` and `ctrl+d` go down and `ctrl+b` and `ctrl+u` go up, by
  what the pane has on screen.
- In the message list, `q` or Esc leaves search results for the folder.
- While typing a search: Enter runs it, Esc cancels, the arrows move, `ctrl+u`
  deletes back to the start, and paste works. An empty line shows the folder.
- While choosing a folder to move to: type to filter, the arrows or `ctrl+n` and
  `ctrl+p` choose, Enter moves, Esc cancels.
- In a message with links, Tab and Shift+Tab move between them, so change pane
  with `h` and `l`. The text and the picture both have links, and the last line
  says where the chosen one goes. In the picture it has a ring round it, and
  image maps have no links there. The source has none.
- With the message pane focused, `f` puts a label on each link on screen, and
  typing the label opens that link. With no link chosen, `y` labels them too, to
  copy one. Labels are letters of `asdfghjkl`, and no Enter is needed. Backspace
  takes a letter back and Esc leaves. Any other key leaves and does nothing
  else. If the labels go because what is under them changed, the last line says
  so, and letters of a label still on their way do nothing either.
- A click on the selection, or on a link, opens it.
- A link whose words name another address than the one it goes to is only chosen
  by its label, or by a click in the picture. The last line shows where it goes,
  and Enter or `o` opens it. The text writes that address beside the words, so a
  click there opens it.

A search is words and quoted phrases, and `from:`, `to:`, `subject:`,
`since:2026-01-31`, `before:`, `is:unread`, `is:flagged` and `has:attachment`.
All of them must match. On Gmail, words are matched by Gmail's own search.

## One message in its own block

`t` opens the current message in a tab of its own, and `f`, from the list or the
folders, in a floating layer. In the message pane, `f` labels the links instead.
The new block shows the header, with the names of the attachments, and the text,
over all of the block. It has no folders or list, its title is the subject, and
opening it marks nothing read. A restart brings it back the same way.

The reader's keys work there: scrolling, links, `f`, `v`, `S`, `i`, `y`, `u`,
`s`, `A`, `ctrl+r` and `?`. `q` or Esc closes the block, and with it its tab or
floating layer.
Archiving, deleting or moving the message closes it too, once the server has
done it. If the message leaves the folder some other way, the block says so and
`q` closes it. One exception: a message more than 2000 down its folder that
another client removes stays on screen.

`r`, `R` and `F` [answer or forward](#writing-mail) the message from there, with
the review pane over all of the block, and `z` takes a send back. `c` and `O` do
nothing: a new message and the Outbox belong to a full mail block. While a draft
of the block is in its editor or under review, the first `q` says where the draft
stays and the second closes. The Outbox of a full mail block lists it. One that
its editor hands back later comes up for review in a full mail block by itself,
and so does either kind in the next full block that opens, if there was none. A
send that is waiting or under way goes out after the block has closed.

## Switching accounts

`a` lists the enabled accounts of the config file, with a check mark on the one
on screen, the unread count of each inbox, and a dot on those with mail that
arrived since you last had them on screen. Choose with `j` and `k`, then Enter, or press Esc. `]` and `[` go to
the next account and the one before. The folders, the list, the preview, the
live updates follow, and the folder pane's
title names the account. A block starts on the account of its `account` option.

## After a restart

When Rex or the plugin restarts, a mail block comes back to the account, folder,
search, message and view that it had, and a block of one message stays one. Coming back marks nothing read. A message
that is gone, or lies more than 2000 messages down its folder, leaves you on the
folder. An account that is gone leaves you on the first one. Rex restores blocks
only while it saves sessions.

rex-mail keeps one small file for each block in the state directory that Rex
gives the plugin. It holds the names of the account and folder, the numbers that
identify the message, the view and the search you typed, and no mail and no
password. Only you can read it. Closing the block removes it.

## Reading and triage

Where the panes are side by side, the selected message shows below the list
after a moment. A message is marked read as soon as you select it: by moving or
clicking onto it, pressing Enter, going into the reader or flagging it. Holding
`j` marks each message that it passes.

A message that rex-mail selects itself stays unread. That is the one selected
when a block opens, after you change folder or search, when a folder is listed
again because it changed on the server, and when the selected message leaves the
list. Mark one unread with `u` and it stays so while it is selected, unless you
open it with Enter. Below 100 columns one pane shows at a time, there is no
preview, and clicking a pane's title goes back.

With the preview up, `v`, `S` and `i` work from the list as they do in the
reader.

Triage keys act on the selected message, or on the one in the reader when the
reader has the keys. A change shows at once and is undone if the server refuses
it. Archive goes to the folder that the server marks for archiving, or to All
Mail on Gmail. Delete goes to Trash; in Trash, or without one, `d` only says so.

The list's first line says `live` while the folder follows the server,
`reconnecting…` while it does not, and `off` if the server refused; `ctrl+r`
tries again. After sleep or a change of network it can take up to two minutes.

A link opens through `rex open`, on the machine of the Rex client that owns the
block, and is copied with OSC 52. `rex open` forwards the port of an address on
the server machine to the client, so rex-mail opens a link only when every
address in it, those in its query and fragment too, is plainly public: a public
IP address, or a domain name that is not kept for this machine or its network.

## Writing mail

An account with an [`smtp` table](docs/config.md) can send.

| Key | Does |
| --- | --- |
| `c` | a new message; in the drafts folder, goes on with the draft selected |
| `r`, `R` | replies to the sender, or to everyone |
| `F` | forwards the message and its attachments |

The draft opens in your editor in a split beside the block. It is header lines,
a blank line and the text. The editor is `[compose] editor` of the config file,
or else `VISUAL` or `EDITOR` as your login shell sets them, or `vi`. An editor
that returns at once, such as a graphical one, needs its option to wait, as in
`editor = ["code", "--wait"]`.

When the editor exits, a review pane takes the place of the reader. It shows
what is wrong with the message, if anything, whom it goes to, the subject, the
attachments and the start of the text. An unchanged or empty draft is discarded.

Every recipient is listed, Bcc too, with the address whole: a sender can put
several into a Reply-To, behind a long name. `y` does nothing until all of them
have been on screen, so a long list has to be scrolled through. The status bar
and the Outbox, which have no room for that, say how many there are.

| Key in the review pane | Does |
| --- | --- |
| `y` | sends |
| `e` | edits again |
| `r` | reads the draft again, if another program has changed it |
| `s` | saves it to the drafts folder |
| `a` | attaches a file, by its path; `~` is your home directory |
| `j k`, `ctrl+f/b d/u`, wheel | scrolls |
| `tab`, `x` | chooses an attachment, takes it off |
| `d d` | discards |
| `esc` | closes the pane and keeps the draft, which `O` lists |

`y` builds the message, attachments and all, and that is what is sent: a later
change of the draft or of a file does not reach it. If something wrote to the
draft while you were reading it, the pane says so and `y` does nothing until you
have read it again.

After `y`, the message waits 5 seconds, and `z` takes it back. Set
`[compose] undo_seconds` to change that. If rex-mail stops during the wait, the
message is not sent: the draft comes back for review.

It goes from the account that the draft was started on, whichever account is on
screen by then. A copy goes to Sent, and the message that was answered is marked
answered, with `↩` before its subject in the list. Every block that shows either
folder has the change at once.

**The Outbox.** A message that cannot reach the server is kept and tried again,
after growing waits and as soon as the account answers, also after a restart. If
the server answers but puts the message off, that goes on for 24 hours, and then
the draft comes back to you with what the server said.

While anything waits, the folder pane has an Outbox row with a count, and `O` or
a click lists it: Enter opens one, to send it now, edit, save or discard it. A
refused password or recipient is not retried: the draft comes back to you. A
draft that is in an editor is listed too, and `r` takes it back from there.

**Not twice.** rex-mail records on disk that it is sending before it speaks to
the server, and that the message was sent as soon as the server has taken it. If
it stops between the two, or the server never answers, the message may or may
not have gone. Then nothing is sent again by itself: the draft comes back and
says so, and sending it again may send it twice.

The copies are not that strict. If rex-mail stops just after it has put a copy in
Sent, or a draft in the drafts folder, and before it has noted that, the folder
can end up with two.

**One at a time.** Only one rex-mail uses a state directory: it locks the drafts,
and nothing is sent without the lock. A second one shows the Outbox, says that
another rex-mail holds it, and takes over when that one ends.

**Quick reply.** "Mail: Quick Reply…" (`rexmail_reply`) asks for one line in a
prompt that says how many recipients there are and names the first. The mail
block then shows the reply, which quotes the message, in its review pane, and
sends it when you press `y`. It only saves you the editor. An empty line cancels.
It runs `rex-mail --reply-info` on the machine that holds your `init.lua`, which
needs the config file and the password there.

A mail block never sends anything without `y` in the review pane.

## Privacy

In the text view, nothing is loaded from the web unless you press `i`, and then
only for the message in the reader. The picture view, which `v` turns on and off,
loads what each message that it shows has on the web, and that tells the sender
that you opened it. Two kinds of message show grey boxes there instead. One is a
message that was unread and that you did not select yourself, such as the first of
a list or one that a program went to: it waits until you press `v` or `i`, or
choose it by moving to it, opening it, clicking it, or pressing `s` or `S`. The
other is junk, which waits for `v` or `i` whatever else you do. Junk is what is in
the folder that `folders.roles` in the config or else your server names as junk,
and in folders called Junk, Spam or Bulk. rex-mail connects to
public addresses only: never to the server machine, a network that machine is
on, a private, link-local or carrier-grade NAT range (which is Tailscale's), or
a redirect to any of those. It loads at most 50 images of 5 MB each in the text
view, and 25 MB in all.

The picture view runs a headless browser on the machine of the Rex server, with
the scripts of the message off and no access to local files. A script of
rex-mail's own reads where the links are. A message whose images wait for a key
may load only what the message carries, and the browser is given a proxy that leads
nowhere. The others load styles, fonts and images through a proxy in
rex-mail that applies the rule above. The browser is the one in
`REXMAIL_BROWSER`, or Chrome or Chromium from `/Applications` or `PATH`.

Previewing a message only fetches it from your mail server. Marking it read is
visible to your other mail clients.

Drafts and the Outbox are files under the state directory that Rex gives the
plugin, one directory for each message, readable only by you. Each holds the
text of the message and, once it is being sent, the message as sent. They are
removed when the message has been sent and filed, saved to the drafts folder or
discarded. Attachments are read from where they are when the message is built.
The plugin's log names drafts by a random ID and says what became of them, not
what they say or to whom.

The copy in the Sent folder has no `Bcc` line.

A message opened by the `goto` method, a pop-out or the block option `message`
is marked read, whoever asked for it. Its images wait for a key that time. Like
any message that you have read, it loads them the next time that the picture view
shows it.

`--list-accounts` prints names and addresses and runs no password command.

`rex-mail --list-unread --json` signs in to every enabled account and prints the
unread messages of each inbox, newest first, at most 100 of them or `--limit N`.
It gives the sender, subject, date and what names the message, and marks nothing
read. "Mail: Unread…" runs it on the machine that holds your `init.lua`, so that
machine needs the config file and the passwords. Choosing a message goes to it
in a mail block of the session, or opens one in a new tab, and marks it read.

## Troubleshooting

**The plugin is not listed.** `rex config check` shows whether `init.lua` loads
and names the plugin. `rex whoami` shows whether it runs, and `rex server logs`
what it wrote. After a change, `rex config reload`.

**The server's paths are long.** Rex puts a plugin's socket under its runtime
directory, and macOS limits a socket path to 103 bytes. Past that the plugin is
left out. Set a short `REX_RUNTIME_DIR`.

**Sign-in failed.** Run `rex-mailctl check`. For Gmail the password must be an
app password, not the account's. A password command runs with the environment of
the Rex server, whose `PATH` may be much shorter than your shell's, so give the
program's absolute path. Then press `ctrl+r`; the config file is read again.

**A link, a pop-out or the handoff says the rex command was not found.** Rex
starts plugins with a short `PATH`. rex-mail looks for `rex` there, then uses
the server that started it, then `~/.local/bin/rex` and the usual install
folders. To name another, set `REXMAIL_REX` to its absolute path in the
plugin's `env`.

**The editor does not open, or the draft is discarded at once.** The editor
must stay until you are done with the file; see [Writing mail](#writing-mail).
It is looked for on the `PATH` of your login shell.

**No picture.** The reader says why. Install Chrome or Chromium, or set
`REXMAIL_BROWSER` in the environment of the Rex server.

## Development

The flake holds every dev dependency. Rex itself comes from your machine.

```sh
nix develop --command make build
nix develop --command make test
nix develop --command make check  # build, test, lint and secret scan
nix develop --command make dev    # isolated Rex server that loads the plugin
```

`make dev` runs a second Rex server with its own HOME, config, state and sockets
under `.dev/`, so it leaves your own server alone. Stop it with Ctrl+C. Set
`REXMAIL_DEV_DIR` to put those files elsewhere, and keep the path short.
`REXMAIL_DEV_RESTORE=true` has that server save and restore sessions, and
`REXMAIL_DEV_CONFIG` names a config file to use in place of the made-up mail.

The same script starts `rex-mail-devimap`, an IMAP server on localhost that
holds made-up mail in memory, and writes `.dev/config.toml` for it. That file
has the account `dev`, and `wrong-password`, which the server turns away.

With `REXMAIL_DEV_SMTP=1 make dev`, the server also takes mail over SMTP and
writes what it gets to `.dev/devimap.log`. Nothing is delivered. To send to it
from another terminal, trust its certificate:

```sh
SSL_CERT_FILE=$PWD/.dev/smtp-ca.pem bin/rex-mailctl send --config .dev/config.toml \
  --account dev --draft draft.txt --yes
```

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

To see where a slow load spends its time, set `REXMAIL_TIMINGS=1` in the
environment of the plugin, which then writes the length of each stage to
stderr. `rex-mail-devimap -far 4 -config FILE` serves four accounts the way a
busy provider far away would, one of them with 50,000 messages, and this
measures how blocks load from it:

```sh
REXMAIL_LOAD_RUNS=3 nix develop --command go test ./cmd/rex-mail -run TestLoadTimes -count=1 -v
```

The plugin protocol is in `internal/rexplugin`, whose `testdata` holds a
server's messages, and in [docs/protocol.md](docs/protocol.md).

`internal/render` turns a raw message into styled lines of text. To see what it
makes of a saved message:

```sh
nix develop --command go run ./internal/render/cmd/emlview file.eml 80
```

`-plain` prints no styles and `-png shot.png`
draws the picture view. The golden files in `internal/render/testdata/golden`
hold the text view of each fixture; after a change, rewrite them with
`go test ./internal/render -update` and read the diff.

## Acknowledgements

[aerc](https://aerc-mail.org) inspired this project. rex-mail follows its
approach to accounts: plain IMAP, with each password supplied by a keychain
entry or a command and never written in the config file. It also borrows aerc's
vim-style keys, and `rex-mailctl import aerc` reads an aerc `accounts.conf`
directly. rex-mail shares no code with aerc.

## License

[MIT](LICENSE).

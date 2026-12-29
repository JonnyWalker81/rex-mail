# Changelog

All notable changes to rex-mail are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [0.1.0] - Unreleased

The first version, for reading, triaging and writing mail. It has been run on
macOS on Apple silicon with Rex 1.1.0-preview.2.

### Changed

- `rex-mail` and `rex-mailctl` take their flags with two dashes only: `--config`,
  not `-config`. `-h` and `--help` print the help, and `--h` no longer does. Help
  and the errors about flags read differently.
- A mail block names its tab `📬 Mail`, with the unread count behind it.
- `f` in the message pane labels the links on screen. From the list and folders
  it still opens the message in a floating layer.
- A click in the picture view on a link whose words name another address chooses
  it and shows where it goes, and no longer opens it.

### Fixed

- A message whose flags changed while it was being fetched no longer opens as
  "empty message", which stayed until rex-mail was restarted.
- `rex-mail --reply-info` refuses a UID that is too large, and no longer takes it
  for another message's.
- Images whose address leaves out `https:` load.
- `y` with Meta or Hyper held no longer sends a draft, and neither do malformed
  key sequences that used to count as a `y`.
- A review pane too narrow to show an address whole does not send to it.
- Recipients count as shown only once the terminal was sent them. A block that
  lost its terminal while drawing counted them before.
- Links, pop-outs, the handoff and the new-mail mark work when `rex` is not on the `PATH` that Rex starts plugins with.
- A second mail block on an account shows what the first one knows at once, and a
  popped-out message shows before its folder is listed. Blocks of an account
  share its connections, 8 at most.
- Big folders list without asking for the number of every message in them, and
  folders show before their unread counts.
- A popped-out message far down its folder shows even while new mail keeps
  arriving. The search for it used to start over each time.
- A server that stops answering is given up on after 20 seconds, not two
  minutes, and a slow load says what it waits for.
- Gmail's "Too many simultaneous connections" is no longer taken for a wrong
  password.

### Added

- A Rex block plugin with a folder list, a message list and a reader, for IMAP
  accounts and Gmail.
- vim's scroll keys, Ctrl with `f`, `b`, `d` and `u`, in every pane.
- `v`, `S` and `i` work on the previewed message without opening it.
- The picture view, `v`, loads images from the web by itself. Junk has grey boxes
  for them until you press `v` or `i`, and an unread message that you did not select
  until you do that or choose it, which flagging it with `s` does too.
- An animation in the reader while a picture is drawn.
- Switching between accounts within a block, with `a`, `]` and `[`.
- A preview of the selected message, which is marked read as soon as you select
  it. A message that rex-mail selects itself stays unread.
- HTML mail as styled text with inline images, as a picture drawn by a headless
  browser, or as source.
- Links are chosen with Tab, opened with Enter, `o` or a click, and copied with
  `y`, in the text and in the picture.
- Link hints: `f` labels the links on screen, and typing a label opens its link,
  or copies it after `y`. A link whose words name another address is only chosen.
- Triage: read or unread, flag, archive, delete to Trash and move.
- New mail in any account marks the mail tab unread in the Rex app. The account
  picker counts each inbox and marks new mail, and the title counts them all.
- `t` and `f` open a message in a tab or floating layer of its own, which shows
  that message and nothing else. `q`, or moving the message, closes it.
- `A` hands the message to a command that `[handoff]` in `config.toml` names,
  such as a coding agent, fenced off as untrusted content.
- A picker of the unread mail of every account, `--list-unread`, and the block
  option `message` to open one.
- A pause of the new-mail mark, for 30 minutes, an hour or until tomorrow.
- A mail block returns to its account, folder, search, message and view after a
  restart of Rex or of the plugin.
- Search of the folder on screen, and live updates of it.
- A versioned `config.toml` that names where each password is kept: the system
  keychain, a command or an environment variable. Folders can be ordered, hidden,
  aliased and given roles.
- `rex-mailctl send`, which sends a draft written in a file over TLS or
  STARTTLS, with attachments, and files a copy in Sent. It asks for `--yes`, and
  `--dry-run` shows the message.
- New messages, replies, reply-all and forwards, written in your editor in a
  split, and sent only after review, with a moment to take the send back.
- `r`, `R` and `F` in a block of one message too.
- `↩` in the list marks a message that was answered.
- An Outbox that keeps what cannot reach the server and sends it later, once.
- Saving to the drafts folder and going on from it, and attaching files.
- A quick reply from the command palette, `rexmail_reply`, which the review pane
  then shows.
- A `from` address and `smtp` settings per account, which `rex-mailctl import
  aerc` fills and `rex-mailctl check` signs in with.
- `rex-mailctl` to write a sample config, import accounts from aerc, validate the
  config and check that accounts sign in.
- A Lua module with Rex actions, optional keybinds and an optional key mode, and
  a Home Manager module.

### Security

- Remote content is loaded only on request, from public addresses only, within
  limits.
- Links are opened only when every address written in them is plainly public.
- Text from mail is cleaned before it reaches the terminal, and rendering is
  limited in what a message can make it do.
- A config file that another user can change is refused.
- A handoff writes the message to a private file, marks every line of it as
  untrusted, and puts only the path of the file on a command line.
- Mail is sent only encrypted, with the server's certificate checked. Headers
  taken from a message cannot add headers or recipients to a reply.
- A draft is sent only from the account it was written on, and never sent again
  by itself when it may already have gone.

### Known limitations

- No saving or opening of received attachments, no HTML composition,
  signatures, templates, signing, encryption, send-later or address book.
- If rex-mail stops while a server is taking a message, it cannot tell whether
  it went, and asks you.
- The copy in Sent has no `Bcc` line.
- No threads, no OAuth, no offline mail, no desktop notifications and no
  permanent delete.
- Search covers one folder, and only the folder on screen and the inboxes are
  watched.
- The tab mark has not been checked against the Rex app.
- Linux is untested.
- Rex does not document the block plugin protocol that rex-mail uses, so a later
  Rex may break it.

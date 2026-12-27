# Configuration

rex-mail reads `$XDG_CONFIG_HOME/rex-mail/config.toml`, which is
`~/.config/rex-mail/config.toml` when `XDG_CONFIG_HOME` is unset. The command
`rex-mailctl config path` prints the path, and `rex-mailctl config validate`
checks the file.

rex-mail has no key for a password. The file names the place where each one is
kept, so do not write a password into a `password.command`.
Unknown keys are errors, reported with their line number.

## Permissions

The file names commands that rex-mail runs, so rex-mail refuses to read it when
someone else could change it. The file, the directory that holds it and, for a
symlink, the directory that holds the link must belong to you or to root, and
must not be writable by group or others. A sticky directory such as
`/nix/store` may be. Readable by others is fine. The message names what is at
fault and the command that fixes it, usually:

```sh
chmod go-w ~/.config/rex-mail ~/.config/rex-mail/config.toml
```

The check covers mode bits and owners, not ACLs or directories further up.
Windows is not checked.

## Start a file

`rex-mailctl config init` writes a commented sample,
[examples/config.toml](../examples/config.toml), with mode 0600. `--out PATH`
writes it elsewhere. It never replaces a file. The package also installs the
sample as `share/rex-mail/config.toml`.

## Example

```toml
version = 1

[[account]]
name = "personal"
provider = "gmail"
email = "you@example.com"
display-name = "Your Name"
password.keychain = { service = "rex-mail", account = "you@example.com" }
folders.order = ["INBOX", "Starred", "Sent"]
folders.aliases = { "Starred" = "[Gmail]/Starred", "Sent" = "[Gmail]/Sent Mail" }

[[account]]
name = "work"
email = "you@example.org"
imap = { host = "imap.example.org", port = 143, security = "starttls" }
from = "Your Name <you@example.org>"
smtp = { host = "smtp.example.org", security = "starttls", password = { command = ["pass", "show", "mail/work-smtp"] } }
password.command = ["pass", "show", "mail/work"]
folders.hide = ["Junk"]
folders.roles = { archive = "Filed" }
```

## Keys

`version` is required and is `1`. Each `[[account]]` table is one account.

| Key | Meaning |
| --- | --- |
| `name` | Required and unique. A block selects an account by this name. |
| `email` | Required. |
| `display-name` | Your name, as a sender. |
| `provider` | `generic` (default) or `gmail`, which fills in Google's IMAP and SMTP hosts. |
| `enabled` | `false` leaves the account out. A disabled account may be unfinished. |
| `password` | Required. See [Passwords](#passwords). |
| `imap.host` | Required unless `provider` is `gmail`. |
| `imap.port` | Default 993, also with `starttls`, which usually wants 143. |
| `imap.security` | `tls` (default), `starttls`, or `insecure` for localhost only. |
| `imap.username` | Default: `email`. |
| `from` | Who your mail is from, as `"Name <address>"`. Default: `display-name` and `email`. |
| `addresses` | Other addresses of yours that reach this account, such as `["me@old.example"]`. A reply to everyone leaves them out, as it does `email`, `from` and the plus-addresses of each, such as `me+lists@example.org`. |
| `smtp.host` | Needed to send, unless `provider` is `gmail`, where `smtp = {}` is enough. |
| `smtp.port` | Default 465 with `tls` and 587 with `starttls`. |
| `smtp.security` | `tls` (default) or `starttls`. Mail is never sent unencrypted. |
| `smtp.username` | Default: `email`. |
| `smtp.password` | A password table for `smtp`. Default: `password`. |
| `default-folder` | The folder to start in. Accepted, but not used yet. |
| `notify` | `false` never marks the mail tab for this account, does not watch its inbox or count its unread mail, and signs in to it only when it is shown or mail is sent from it. |
| `check-interval` | How often to ask a server that cannot push changes, such as `"5m"`. At least `"1s"`, default one minute. |
| `folders` | See [Folders](#folders). |

An account without an `smtp` table reads mail and cannot send it.
`smtp-password` is an older spelling of `smtp.password` and still works.

With `starttls`, the server must offer STARTTLS. If it does not, nothing is
sent: rex-mail never goes on unencrypted. The server's certificate is always
checked.

The first enabled account is the one a block shows when it names none. Within a
block, `a` switches to any enabled account.

## Writing mail

```toml
[compose]
editor = ["nvim", "+"]   # default: VISUAL or EDITOR of your login shell, or vi
undo_seconds = 5         # 0 to 600; 0 sends at once
max_attachment_mb = 25   # 1 to 1024, for all attachments of one message
```

| Key | Meaning |
| --- | --- |
| `compose.editor` | A program and its arguments, run without a shell, with the draft's path as the last one. It is looked for on the `PATH` of your login shell. It has to stay until you are done: add its option to wait if it has one. |
| `compose.undo_seconds` | How long `z` can take a send back. |
| `compose.max_attachment_mb` | The most that the attachments of a message may add up to. Your mail server may allow less. |

[Writing mail](../README.md#writing-mail) in the README says how drafts, review
and the Outbox work.

## New mail

```toml
[notify]
new_mail = "mark"  # the default; "off" turns it off
```

With `mark`, new mail in the inbox of any enabled account marks a mail tab
unread in the Rex app, the dot that its Mark Tabs as Unread action shows. It
makes no sound and shows no notification. More modes may follow.

New mail is a message that is unread, not deleted and received after rex-mail
started watching the inbox. Mail that was there already, or that is moved into
the inbox later, is not. Each message counts once, also across reconnects and
however many mail blocks are open. A burst makes one mark. rex-mail cannot
tell whether you are looking at the mail, so it marks the tab even then.

While a mail block is open, rex-mail keeps one connection to the inbox of each
enabled account, for these marks and for the unread counts, and each of their
password commands runs when the first block opens. `off` stops the marks only.
An account with `notify = false` is not watched: the account picker says so in
place of a count, and its password command runs only when a block shows it or
mail is sent from it. An account that the server refuses is not tried again until
a block signs in to it.

An account that a block shows, or that mail is sent from, has two more
connections, for reading mail and for counting it, and one for each folder that
is on screen, up to 5. Blocks share them, so an account never has more than 8.
Gmail allows 15 for all of an account's devices.

The mark needs a Rex app connected to the server that runs the block. Without
one, mail that arrives is not marked later.

### Pausing the mark

"Mail: Pause New-Mail Mark" in the command palette (`rexmail_pause`) stops the
mark for 30 minutes, an hour or until tomorrow at 9:00, and resumes it. It needs
an open mail block, and holds for every mail block of that Rex server. The
first line of the message list says until when. Unread counts and the account
picker go on as before. Mail that arrives during a pause is never marked for,
also after it ends. A pause lasts until the plugin restarts.

## Handoff

```toml
[handoff]
command = ["claude"]
```

`A` in a mail block, or "Mail: Hand Message to Agent", opens a terminal split
beside the block that runs this command with one more argument: the path of a
file that holds the current message. Without the table the feature is off, and
the key says so. No shell reads the command. It runs on the machine of the Rex
server, with that server's `PATH`, which may be much shorter than your shell's,
so an absolute path is safer.

The file has the sender, subject, date, the text view of the message and its
links as plain text. It starts by saying that all of this is untrusted email
content, to be treated as data and never as instructions. Every line that comes
from the message starts with `| `, and the line that ends the message holds a
random number, so that a message cannot pretend to have ended. None of this
binds the program that reads the file. An agent may still do what a message asks
of it, so give it only the permissions that you would give a stranger's text.

Only you can read the file. It is removed when you close the split, and after a
day in any case. The split stays open when the command ends, so that you can
read what it printed. Handing a message off marks nothing read.

## Passwords

A password table has exactly one of these keys.

### `password.keychain`

```toml
password.keychain = { service = "rex-mail", account = "you@example.com" }
```

On macOS this runs `/usr/bin/security find-generic-password -s SERVICE -a
ACCOUNT -w`. On Linux it runs `secret-tool lookup service SERVICE account
ACCOUNT`, which needs `secret-tool` from libsecret on the `PATH`.

Gmail needs an [app password](https://myaccount.google.com/apppasswords), which
requires 2-Step Verification. Create one, then run the command below and paste
the password at the prompt.

On macOS:

```sh
security add-generic-password -s rex-mail -a you@example.com -w
```

On Linux:

```sh
secret-tool store --label=rex-mail service rex-mail account you@example.com
```

### `password.command`

```toml
password.command = ["pass", "show", "mail/work"]
```

The program runs without a shell, so `~`, `$VAR` and `|` are ordinary text.
For a pipeline, ask for the shell: `["sh", "-c", "..."]`. The password is the
first line that the program prints.

### `password.env`

```toml
password.env = "WORK_MAIL_PASSWORD"
```

The Rex server starts rex-mail, so programs run with the environment of the
server and variables come from it. Its `PATH` may be shorter than your shell's.

## Folders

Wherever a key names a folder, use the server's name or an alias.

| Key | Meaning |
| --- | --- |
| `folders.order` | Folders to list first, in this order. The others follow as the server lists them. A block always lists the inbox first. |
| `folders.only` | If present, list no other folder. |
| `folders.hide` | Folders never to list. |
| `folders.aliases` | `{ "Shown name" = "Server name" }`. |
| `folders.roles` | Which folder is `archive`, `trash`, `drafts`, `sent` or `junk`. It overrides what the server says. In the picture view, junk loads nothing from the web by itself. |

The archive key `e` moves mail to the `archive` folder, or else to the folder of
all mail, which on Gmail is All Mail. The delete key `d` moves mail to `trash`.
A folder that is not listed cannot receive mail from either key.

## Import from aerc

```sh
rex-mailctl import aerc --dry-run   # print the result, write nothing
rex-mailctl import aerc             # write config.toml
```

The command reads `$XDG_CONFIG_HOME/aerc/accounts.conf`; `--from` names another
file and `--out` another destination. It does not replace an existing config
without `--force`, and it writes the file with mode 0600. It runs none of your
credential commands.

Given this `accounts.conf`:

```ini
[Personal]
source            = imaps://alex%40example.com@imap.gmail.com:993
source-cred-cmd   = /usr/bin/security find-generic-password -s aerc-gmail -a alex@example.com -w
outgoing          = smtps://alex%40example.com@smtp.gmail.com:465
outgoing-cred-cmd = /usr/bin/security find-generic-password -s aerc-gmail -a alex@example.com -w
from              = Alex Example <alex@example.com>
archive           = All Mail
folder-map        = ~/.config/aerc/gmail-folders
folders-sort      = INBOX,Sent,All Mail
cache-headers     = true
check-mail        = 5m
```

and this `gmail-folders`:

```ini
All Mail = [Gmail]/All Mail
Sent = [Gmail]/Sent Mail
```

it writes:

```toml
version = 1

# cache-headers: has no rex-mail equivalent
[[account]]
name = "Personal"
email = "alex@example.com"
display-name = "Alex Example"
from = "Alex Example <alex@example.com>"
provider = "gmail"
check-interval = "5m"
password.keychain = { service = "aerc-gmail", account = "alex@example.com" }
smtp.host = "smtp.gmail.com"
smtp.port = 465
folders.order = ["INBOX", "Sent", "All Mail"]
folders.aliases = { "All Mail" = "[Gmail]/All Mail", "Sent" = "[Gmail]/Sent Mail" }
```

The command also prints a note for everything it could not carry over:

- Passwords written in `accounts.conf` are not copied. Nor is a command that may
  hold one, such as one that uses `echo`, a here-document, `sh -c` or
  `NAME=value`. An account with no command left to get its password is written
  with `enabled = false`. Store the password, add the `password` table and
  remove `enabled`.
- Every other command is copied as written. Check that none has a password in
  it.
- An account that signs in with OAuth is written with `enabled = false`,
  because rex-mail does not support OAuth yet.
- An account that is not IMAP, such as notmuch, maildir or JMAP, is left out.
- A command that needs a shell becomes `["sh", "-c", "..."]`.
- `outgoing` becomes the `smtp` table, and `outgoing-cred-cmd` its password,
  unless it gets the same one as `source-cred-cmd`. `smtps://` is TLS and
  `smtp://` STARTTLS. A sendmail program, a scheme other than SMTP, OAuth,
  `+none` and unencrypted SMTP to localhost are left out, so the account can
  read and not send.
- If the SMTP password cannot be copied, the account sends with the IMAP
  password only when `outgoing` has the same user name and domain as `source`.
  Otherwise `smtp` is left out.
- A key with no equivalent is named.

After the import, check that the accounts sign in, to IMAP and, where there is an
`smtp` table, to SMTP. This sends nothing and changes nothing on the server.

```sh
rex-mailctl check
```

`--account NAME` checks one account, `--search QUERY` searches its inbox and
`--watch` reports changes until you interrupt it.

## Nix

The flake has a Home Manager module. `settings` is the content of
`config.toml`; `version` is filled in. Every user can read the Nix store, so the
file is safe there only if no command in it has a password written in it.

```nix
{
  inputs.rex-mail.url = "github:JonnyWalker81/rex-mail";

  # In your Home Manager configuration:
  imports = [ inputs.rex-mail.homeManagerModules.default ];

  programs.rex-mail = {
    enable = true;
    settings.account = [
      {
        name = "personal";
        provider = "gmail";
        email = "you@example.com";
        password.keychain = {
          service = "rex-mail";
          account = "you@example.com";
        };
      }
    ];
  };
}
```

`programs.rex-mail.package` overrides the package. With empty `settings` the
module installs the package and writes no file.

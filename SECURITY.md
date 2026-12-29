# Security

rex-mail is early software with one released line: the latest commit on `main`.
Fixes land there.

## Report a vulnerability

Use GitHub's private vulnerability reporting: on the repository's **Security**
tab, choose **Report a vulnerability**. Please do not open a public issue or pull
request for it.

Include:

- what an attacker controls, such as a message, a server or a local file, and
  what they get;
- the steps to reproduce it, with a made-up message or config that uses
  `example.com` addresses;
- the commit of rex-mail, the Rex version and the operating system.

Do not send real mail, passwords, tokens or your own config file.

## Scope

Treat all mail content as hostile: headers, bodies, attachment names, folder
names and anything a link or an image refers to. A way for it to run a command,
read a file, reach a private network address, write control sequences to your
terminal, or learn a password is in scope. So is a way for another user of the
machine to make rex-mail run a command.

## What rex-mail aims to guarantee

- In the text view, nothing is loaded from the web unless you press `i`, and then
  only for the message that is open.
- The picture view, which `v` turns on and off, loads what the message that it
  shows has on the web. One that is unread when it is shown and that you did not
  select yourself waits until you press `v` or `i` there or choose it: by moving to
  it, opening it, clicking it, or pressing `s` or `S`. One in a folder known as junk
  waits for `v` or `i`. One that you or a program marked read loads when it is shown
  again.
- Images and other content of a message are fetched from public addresses only:
  not from this machine, a network it is on, a private, link-local or
  carrier-grade NAT range, or a redirect to any of those. The number and size of
  what is loaded are bounded.
- The picture view draws HTML in a headless browser with the scripts of the
  message off and no access to local files. The one script that runs there is
  rex-mail's own, which reads where the links are, and the page's policy allows
  no other. While a message waits for a key, the page may load only
  what the message carries.
- Text taken from mail is cleaned of control characters before it reaches the
  terminal.
- The config file has no key for a password. rex-mail refuses a config file that
  another user can change, because the file names commands that it runs.
- A handoff puts no text of a message on a command line or in the environment,
  and writes it to a file that only you can read, where no line of the message
  can end the part marked as untrusted. What the program that reads the file
  then does is not something rex-mail can guarantee.
- `rex-mailctl import aerc` does not copy passwords written in aerc's config,
  and leaves out a credential command that looks as if it holds one.
- Unencrypted IMAP is allowed to localhost only, and mail is never sent
  unencrypted.
- A mail block sends nothing without `y` in the review pane, with no exceptions.
  A quick reply and the block methods only put a draft there.
- `y` sends only once the address of every recipient has been on screen, whole.
- What is sent is what the review pane showed when you pressed `y`. The message
  is built once, then, and a draft that changed on disk since you read it is not
  sent.
- A reply goes out from the account that received the message.
- Drafts and the Outbox are files that only you can read.

A way around any of these is a vulnerability.

## Known gaps

- **The link check is lexical.** A link is opened only if the hosts written in
  it look public. rex-mail does not resolve the name, and a public name can
  point to any address. Read a link before you open it.
- **A picture shows only what the message shows.** The text view writes where a
  link goes after words that name another address. The picture view cannot. A
  click or a label only chooses such a link there, and the last line says where
  it goes. That is for a link whose words are an address and nothing else. An address
  in an image, among other words or added by the page's styles is not noticed, so
  a click or a label opens the link at once. To read where it goes first, choose
  it with Tab and read the last line.
- **Loading remote content tells the sender something.** Their server sees the IP
  address of the machine that runs rex-mail, and learns that you opened the
  message. In the picture view that takes no key, so go back to the text before you
  move to a message whose sender should not know. `v` does that when the last line
  says `v text`.
- **The picture view relies on your browser.** A flaw in Chrome or Chromium that
  a crafted page can reach is exposed through it. Keep the browser up to date.
- **The config check reads modes and owners**, of the file and its directory. It
  does not read ACLs or check directories further up, and does nothing on
  Windows.
- **The import cannot know every way to hide a password** in a command. Read the
  commands that it copies.
- **The password is in memory** while rex-mail runs, and an app password for
  Gmail gives access to all of the account's mail.
- **Block methods act for any caller.** `goto`, `popout` and the block option
  `message` mark that message read. `quick_reply` puts a reply to the block's
  current message, with the caller's text, before you to review.
- **The copy in Sent has no `Bcc` line.**
- Linux is untested.

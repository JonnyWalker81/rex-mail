# The Rex block plugin protocol

Rex does not document this protocol. What follows was read off a running
Rex 1.1.0-preview.2 server (API revision 64) on macOS while building rex-mail.
It describes one build, may be incomplete or wrong, and may change in any later
one. `internal/rexplugin` implements it, and its `testdata` holds captured
messages.

## Declaring a plugin

`rex.plugin{ name = ..., command = { ... }, settings = { ... } }` in `init.lua`.
The server starts the command, and `rex config reload` starts and stops plugins
as the file changes. `rex whoami` lists each plugin's state.

The process gets `REX_PLUGIN_PIPES`, `REX_SERVER` and `REX_RUNTIME_DIR` in its
environment. Each line it writes to stderr goes into the server's log.

## Control pipe

`REX_PLUGIN_PIPES` is `<read fd>,<write fd>`. Both directions carry one JSON
object per line, with a `type`.

A host message with an `id` wants one reply,
`{"type":"reply","id":N,"result":{}}`, or
`{"type":"reply","id":N,"error":{"code":...,"message":...}}`. rex-mail uses the
codes `conflict`, `not_found`, `unsupported` and `internal`. Such messages carry
`timeout_ms`.

### Handshake

The host sends `hello` with `api_revision`, `rex_version`, `name`, `state_dir`,
`scratch_dir`, `host_id`, `settings` (from `rex.plugin`, absent without any),
`data_endpoint` (a Unix socket path) and, on a server that saves sessions,
`sessions_saved`.

The plugin answers
`{"type":"welcome","api_revision":64,"version":...,"creators":[...]}`. A creator
has a `name` of two or more dot-separated labels, `title`, `description` and
`flavors`; a flavor has a `name`, `title`, `description`, `ui`
(`["terminal"]`) and `options_schema`. The full flavor name that users see is
`<creator>.<flavor>`.

### Block methods

A creator may declare
`"api":{"methods":{"<name>":{"title","description","input_schema","output_schema"}}}`,
and a flavor may list `"methods":["<name>"]`. The server then offers each as
`<creator>.<name>`, to `rex api call` with `session_id`, `block_id` and `args`,
and to `rex.call` in Lua. It sends the plugin a `block.call`, such as:

```json
{"type":"block.call","id":2,"block_id":"block:...","method":"goto","args":{"to":"there"},"caller":{"client_id":"client:...","principal":{...}}}
```

The reply's `result` is what the caller gets. A plugin cannot send such a call,
or create blocks, over this pipe. rex-mail runs the `rex` command for that.

A block keeps the list of methods that its flavor had when it was created or
when the server last restored it. A plugin restart with a new version does not
add methods to the blocks that are open. A server restart does.

### Blocks

| Message | Fields | Answer |
| --- | --- | --- |
| `block.create` | `id`, `session_id`, `block_id`, `creator`, `flavor` (without the creator), `options`, `caller` | reply |
| `block.restore` | `id`, `session_id`, `block_id`, `creator`, `flavor`, `options` | reply |
| `block.event` | `block_id`, `seq`, `event` (`type`, `payload`) | `{"type":"ack","block_id":...,"seq":N}` |
| `block.snapshot` | `id`, `block_id`, `dir` | reply |
| `block.call` | `id`, `block_id`, `method`, `args`, `caller` | reply, with the method's result |
| `block.close` | `id`, `block_id` | reply |
| `ping` | `id` | reply |
| `stopping` | none | none |
| `shutdown` | `grace_ms` | `{"type":"bye"}`, then exit |

Every `block.event` must be acknowledged: a host that gets no ack restarts the
plugin after five seconds. Events seen include `session_attached`,
`session_view_changed`, `owner_changed`, `client_connected`,
`client_disconnected` and `block_event`, which carries what other blocks of the
session report.

### Restore

A server that saves sessions sends `block.restore` in place of `block.create`
after it restarts, and also after the plugin restarts or crashes, with the same
block and session IDs. It has `options` if the block was created with any. A
block that was not closed by the user gets no `block.close` when the server or
the plugin stops.

The protocol offers two places to keep a block's state.

- `block.snapshot` names a `dir` to write into. What is written there comes back
  as `dir` in `block.restore`. It was seen only before a plugin restart and after
  `stopping`, and once soon after a block was created. Keys, focus and labels
  did not bring one, over two minutes of watching. A plugin cannot ask for one,
  so after a crash the saved copy may be far out of date.
- `state_dir` in `hello` is a directory that lasts across plugin and server
  restarts.

rex-mail uses `state_dir`: one file for each block, `blocks/<block ID>.json`,
written whenever the block moves and removed on `block.close`. It answers
`block.snapshot` without saving anything.

## Terminal stream

The host asks for a block's terminal with `terminal.open`: `id`, `block_id`,
`stream_id`, `token`, `size` and `env` (`TERM`, `COLORTERM`). The plugin
connects to `data_endpoint`, sends the byte `0x01` and then the 16 bytes of the
token (base64url without padding in the message), and replies.

The stream is asymmetric. The plugin writes plain VT bytes with no framing. The
host writes frames of `[type u8][length u32 big-endian][payload]`:

| Type | Payload |
| --- | --- |
| 1 | input bytes, as a terminal would send them; a sequence may be split |
| 2 | resize: four u32, big-endian: columns, rows, cell width, cell height |
| 3 | watched; rex-mail ignores it |

`data.cancel` (`block_id`, `stream_id`, `cause`) ends a stream from the host's
side. A later `terminal.open` gives the same block a new one, whose terminal
content must be taken as unknown.

### Sizes

A block's terminal is opened only once the block has a size. With no app
attached, `rex block call -b BLOCK resize '{"columns":80,"rows":24}'` gives it
one, with cells of 8 by 16 pixels.

The data socket is at `<runtime dir>/plugins/<8 hex>/<pid>/0.sock`. When that
path is longer than a Unix socket path may be (103 bytes on macOS), the server
leaves the plugin out.

## What the block's terminal takes

The server's terminal took these from the plugin:

- the alternate screen and synchronized output;
- the Kitty keyboard protocol's disambiguation, SGR mouse reports, bracketed
  paste;
- Kitty graphics, with direct placement and with Unicode placeholders;
- `OSC 2`, which sets the title that the block's `title` method returns;
- `OSC 52`, which is meant to reach the clients' clipboards. That it does has
  not been checked against an app.

The server also raises `bell` for BEL, `desktop_notification` for OSC 9 and
OSC 777 and `progress_report` for OSC 9;4 from a plugin block. It answers an
OSC 7501 query but keeps no status that a plugin block reports.

## Marking a tab

rex-mail uses no sequence for new mail. It asks each client of kind `app`, with
`client.perform`, to run `client.tab.unread` with `block_id`, `session_id` and
`unread`. The action and its argument names were read from Rex.app 1.1.0 and
tried against a stand-in client, not the app.

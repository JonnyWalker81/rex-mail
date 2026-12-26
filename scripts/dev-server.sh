#!/usr/bin/env bash
# Run an isolated foreground Rex server that loads the built rex-mail plugin.
# It gets its own HOME, config, state directory and socket, so it cannot touch
# your running Rex server. Ctrl+C stops it.
#
# Environment:
#   REXMAIL_DEV_DIR  where the scratch files go (default .dev in the repo)
#   REX_BIN          the rex executable (default: rex on PATH)
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
dir=${REXMAIL_DEV_DIR:-$root/.dev}
rex=$(command -v "${REX_BIN:-rex}")
bin=$root/bin/rex-mail
sock=$dir/rex.sock

[ -x "$bin" ] || { echo "dev-server: $bin is missing, run 'make build'" >&2; exit 1; }
# macOS limits a Unix socket path to 103 bytes. The server puts the plugin data
# socket at $dir/run/plugins/<8 hex>/<pid>/0.sock, 35 bytes past $dir, and
# leaves the plugin out when that is too long.
[ "${#dir}" -le 68 ] || { echo "dev-server: path too long for Unix sockets, set REXMAIL_DEV_DIR: $dir" >&2; exit 1; }

mkdir -p "$dir/home" "$dir/state" "$dir/run"
printf 'rex.plugin({ name = "rexmail", command = { [[%s]] } })\n' "$bin" >"$dir/init.lua"

echo "socket: unix://$sock"
echo "client: rex -S unix://$sock --autostart=false"

# env -i keeps REX_SERVER, REX_BLOCK and friends of an outer Rex terminal out.
exec env -i HOME="$dir/home" PATH="$PATH" TMPDIR=/tmp SHELL=/bin/sh LANG=en_US.UTF-8 REX_RUNTIME_DIR="$dir/run" \
	"$rex" server run \
	--listen "unix://$sock" \
	--state-dir "$dir/state" \
	--config "$dir/init.lua" \
	--restore=false

#!/usr/bin/env bash
# Run an isolated foreground Rex server that loads the built rex-mail plugin.
# It gets its own HOME, config, state directory and socket, so it cannot touch
# your running Rex server. Its terminals run /bin/sh with that HOME, not your
# login shell with your settings. Its mail comes from rex-mail-devimap, an in-memory
# IMAP server on localhost that stops with the Rex server. Ctrl+C stops both.
#
# Environment:
#   REXMAIL_DEV_DIR  where the scratch files go (default .dev in the repo)
#   REX_BIN          the rex executable (default: rex on PATH)
#   REXMAIL_DEV_BIN  what Rex runs as the plugin (default bin/rex-mail)
#   REXMAIL_DEV_CONFIG   a config file of your own to use instead of starting
#                        rex-mail-devimap, to keep the mail across restarts
#   REXMAIL_DEV_RESTORE  true to save sessions and restore them at the next start
#   REXMAIL_DEV_SMTP if set, rex-mail-devimap also takes mail over SMTP, and the
#                    config lets the account "dev" send to it. Nothing is
#                    delivered. The Rex server then trusts only that server's
#                    certificate, so it loads nothing else over TLS.
set -euo pipefail
# rex-mail refuses a config file that others can write.
umask go-w

root=$(cd "$(dirname "$0")/.." && pwd)
dir=${REXMAIL_DEV_DIR:-$root/.dev}
rex=$(command -v "${REX_BIN:-rex}")
bin=${REXMAIL_DEV_BIN:-$root/bin/rex-mail}
devimap=$root/bin/rex-mail-devimap
config=${REXMAIL_DEV_CONFIG:-$dir/config.toml}
sock=$dir/rex.sock

[ -x "$bin" ] && [ -x "$devimap" ] || { echo "dev-server: binaries are missing, run 'make dev'" >&2; exit 1; }
# macOS limits a Unix socket path to 103 bytes. The server puts the plugin data
# socket at $dir/run/plugins/<8 hex>/<pid>/0.sock, 35 bytes past $dir, and
# leaves the plugin out when that is too long.
[ "${#dir}" -le 68 ] || { echo "dev-server: path too long for Unix sockets, set REXMAIL_DEV_DIR: $dir" >&2; exit 1; }

mkdir -p "$dir/home" "$dir/state" "$dir/run" "$dir/bin"
ln -sf "$root/lua/rexmail.lua" "$dir/rexmail.lua"
printf 'require("rexmail").setup({ bin = [[%s]], config = [[%s]] })\n' "$bin" "$config" >"$dir/init.lua"

# On macOS Rex asks dscl for the account's login shell, whatever SHELL says, and
# starts it through login, which sets HOME and SHELL back to the account's.
cat >"$dir/bin/sh" <<EOF
#!/bin/sh
unset EDITOR VISUAL ENV BASH_ENV ZDOTDIR XDG_CONFIG_HOME
HOME='$dir/home' SHELL='$dir/bin/sh' exec /bin/sh "\$@"
EOF
printf '#!/bin/sh\necho "UserShell: %s"\n' "$dir/bin/sh" >"$dir/bin/dscl"
chmod +x "$dir/bin/sh" "$dir/bin/dscl"

trust=()
if [ -z "${REXMAIL_DEV_CONFIG:-}" ]; then
	# exec below keeps this shell's process ID, so devimap sees the Rex server as
	# its parent and exits with it.
	rm -f "$config"
	smtp_flags=()
	if [ -n "${REXMAIL_DEV_SMTP:-}" ]; then
		ca=$dir/smtp-ca.pem
		smtp_flags=(-smtp 127.0.0.1:0 -smtp-ca "$ca")
		trust=(SSL_CERT_FILE="$ca")
	fi
	"$devimap" -config "$config" ${smtp_flags[@]+"${smtp_flags[@]}"} >"$dir/devimap.log" 2>&1 &
	for _ in {1..100}; do [ -f "$config" ] && break; sleep 0.1; done
	[ -f "$config" ] || { echo "dev-server: rex-mail-devimap did not start:" >&2; cat "$dir/devimap.log" >&2; exit 1; }
fi

echo "config: $config"
echo "socket: unix://$sock"
echo "client: rex -S unix://$sock --autostart=false"
[ -z "${REXMAIL_DEV_SMTP:-}" ] || echo "mail sent: $dir/devimap.log, trusted with SSL_CERT_FILE=$dir/smtp-ca.pem"

# env -i keeps REX_SERVER, REX_BLOCK and friends of an outer Rex terminal out.
exec env -i HOME="$dir/home" PATH="$dir/bin:$PATH" TMPDIR=/tmp SHELL="$dir/bin/sh" LANG=en_US.UTF-8 REX_RUNTIME_DIR="$dir/run" \
	${trust[@]+"${trust[@]}"} \
	"$rex" server run \
	--listen "unix://$sock" \
	--state-dir "$dir/state" \
	--config "$dir/init.lua" \
	--restore="${REXMAIL_DEV_RESTORE:-false}"

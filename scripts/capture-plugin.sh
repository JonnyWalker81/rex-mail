#!/usr/bin/env bash
# Stand in for rex-mail in the dev server, and keep what Rex sends it on the
# control pipe in capture.jsonl beside the server's run directory, which is
# .dev/capture.jsonl unless REXMAIL_DEV_DIR says otherwise. Start it with
#
#   REXMAIL_DEV_BIN=$PWD/scripts/capture-plugin.sh nix develop --command make dev
#
# The capture holds paths of this machine and stream tokens. CONTRIBUTING.md
# says what to replace before committing any of it.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
IFS=, read -r from to <<<"${REX_PLUGIN_PIPES:?run this as a Rex plugin}"
exec env REX_PLUGIN_PIPES="9,$to" "$root/bin/rex-mail" 9< <(exec tee -a "$REX_RUNTIME_DIR/../capture.jsonl" <&"$from")

#!/usr/bin/env bash
# beforeSubmitPrompt: records an opt-in reply; never blocks.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
export DEMARKUS_BRAND_FILE
# On failure: logs, prints {"continue":true}, exits 0.
[ -x "${BIN}" ] || { echo '{"continue":true}'; exit 0; }
"${BIN}" consent --event prompt --format cursor || {
  echo "[demarkus] opt-in question failed (exit $?); prompt passed" >&2
  echo '{"continue":true}'
}

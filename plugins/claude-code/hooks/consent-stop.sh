#!/usr/bin/env bash
# Stop: saves a consent brand's queued opt-in answers.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
[ -x "${BIN}" ] || exit 0
DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
export DEMARKUS_BRAND_FILE
"${BIN}" consent --event settle </dev/null || echo "[demarkus] consent settle exited $?" >&2
exit 0

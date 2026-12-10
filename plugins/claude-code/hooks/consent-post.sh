#!/usr/bin/env bash
# PostToolUse on AskUserQuestion: an accepted opt-in adds guidance.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
[ -x "${BIN}" ] || exit 0
DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
export DEMARKUS_BRAND_FILE
"${BIN}" nudge --event consent --format claude --consent-brand || echo "[demarkus] consent nudge exited $?" >&2
exit 0

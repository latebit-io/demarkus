#!/usr/bin/env bash
# beforeMCPExecution adapter for the ADR promote nudge. Cursor's after-call hook
# cannot speak to the agent, so the nudge rides the pre-call hook (the binary
# only needs the publish path and the promote-target config). Fails open.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
export DEMARKUS_BRAND_FILE
[ -x "${BIN}" ] || exit 0
"${BIN}" nudge --event promote --format cursor || { echo "[demarkus] promote nudge exited $?; skipping" >&2; exit 0; }

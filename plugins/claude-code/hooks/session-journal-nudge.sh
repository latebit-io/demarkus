#!/usr/bin/env bash
# Stop adapter for the session-end journal nudge. The shared demarkus-plugin
# binary reads the Stop payload, scans the transcript, applies the loop guards
# (stop_hook_active, once-per-session sentinel) and emits decision:block.
# Fails open: a missing binary or a failed nudge never blocks the Stop.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
[ -x "${BIN}" ] || exit 0
# A consent brand's brand.json sits beside its guidance.
DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
export DEMARKUS_BRAND_FILE
NUDGE_ARGS=(--format claude)
if grep -q '"consent_mode": "opt-in"' "${DEMARKUS_BRAND_FILE}" 2>/dev/null; then
  NUDGE_ARGS+=(--consent-brand)
fi
"${BIN}" nudge --event session-end "${NUDGE_ARGS[@]}" || {
  echo "[demarkus] session-end nudge failed (exit $?); skipping" >&2
}
exit 0

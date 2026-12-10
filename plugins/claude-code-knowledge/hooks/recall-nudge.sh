#!/usr/bin/env bash
# UserPromptSubmit adapter. The shared demarkus-plugin binary decides the recall
# reminder for this surface (it reads its own config and only nudges when the
# prompt reads like recall), so this just pipes the hook payload through.
# Fails open (no output) when the binary isn't installed yet.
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
"${BIN}" nudge --event recall --surface knowledge "${NUDGE_ARGS[@]}" || exit 0

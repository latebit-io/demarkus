#!/usr/bin/env bash
# PostToolUse gate: a warn waits for the next model call.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
payload=""
[[ -t 0 ]] || IFS= read -r -d '' payload || true
out=""
if [[ -x "${BIN}" && "${payload}" == *mark_* ]]; then
  DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
  export DEMARKUS_BRAND_FILE
  out="$("${BIN}" gate --format antigravity-post <<<"${payload}")" || echo "[demarkus] gate-post exited $?" >&2
fi
[[ -n "${out}" ]] || out='{}'
printf '%s\n' "${out}"

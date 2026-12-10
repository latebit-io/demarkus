#!/usr/bin/env bash
# sessionStart adapter (knowledge): bootstrap the shared binary (no local server),
# then emit knowledge guidance as Cursor additional_context. Bootstrap chatter
# goes to stderr; stdout carries only the binary JSON. Fails open.
set -uo pipefail
HOOK_DIR="$(cd "$(dirname "$0")" && pwd)"
GUIDANCE_FILE="${HOOK_DIR}/../context/session-guidance.md"
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
# A consent brand passes its payload: the chat id.
GUIDANCE_ARGS=(--format cursor)
PAYLOAD=""
if grep -q '"consent_mode": "opt-in"' "${HOOK_DIR}/../context/brand.json" 2>/dev/null; then
  [[ -t 0 ]] || IFS= read -r -t 2 -d '' PAYLOAD || true
  GUIDANCE_ARGS+=(--consent-brand)
fi

bash "${HOOK_DIR}/../scripts/bootstrap.sh" >&2 || echo "[demarkus] bootstrap failed; gates and guidance are unavailable this session" >&2
[[ -x "${BIN}" ]] || exit 0
printf '%s' "${PAYLOAD}" | "${BIN}" guidance --surface knowledge --guidance-file "${GUIDANCE_FILE}" "${GUIDANCE_ARGS[@]}" || { echo "[demarkus] guidance exited $?; no guidance injected" >&2; exit 0; }

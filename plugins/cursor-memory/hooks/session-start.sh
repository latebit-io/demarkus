#!/usr/bin/env bash
# sessionStart adapter (memory). Ensure the shared demarkus-plugin binary is
# present (bootstrap.sh; Cursor connects MCP servers before this hook ends, so
# the launcher cannot be waited for), reprovision only a configured, unhealthy
# setup, then emit the session guidance as Cursor's additional_context.
# Provisioning chatter goes to stderr; stdout carries only the binary's JSON.
set -euo pipefail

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

bash "${HOOK_DIR}/../scripts/bootstrap.sh" 1>&2 || echo "[demarkus] bootstrap failed; memory tools may be unavailable this session" >&2
[[ -x "${BIN}" ]] || exit 0
"${BIN}" provision if-configured 1>&2 || echo "[demarkus] provision exited $?; memory may be unavailable this session" >&2
printf '%s' "${PAYLOAD}" | "${BIN}" guidance --surface memory --guidance-file "${GUIDANCE_FILE}" "${GUIDANCE_ARGS[@]}" || { echo "[demarkus] guidance exited $?; no guidance injected" >&2; exit 0; }

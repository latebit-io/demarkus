#!/usr/bin/env bash
# SessionStart hook (memory). scripts/mcp-launch.sh installs the binaries and
# provisions on the host; this hook reprovisions only a configured, unhealthy
# setup, then emits the session guidance the binary builds. stdout carries
# only that context.
set -euo pipefail

HOOK_DIR="$(cd "$(dirname "$0")" && pwd)"
GUIDANCE_FILE="${HOOK_DIR}/../context/session-guidance.md"
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
# A consent brand fails closed and passes its payload.
GUIDANCE_ARGS=(--format claude)
PAYLOAD=""
if grep -q '"consent_mode": "opt-in"' "${HOOK_DIR}/../context/brand.json" 2>/dev/null; then
  if [[ ! -x "${BIN}" ]]; then
    echo "Memory is off this session: demarkus-plugin is missing, so consent cannot be checked and every memory call is refused."
    exit 0
  fi
  [[ -t 0 ]] || IFS= read -r -t 2 -d '' PAYLOAD || true
  GUIDANCE_ARGS+=(--consent-brand)
fi

# No binary: a sandbox that cannot see the host's ~/.demarkus (Cowork), or the
# launcher's first run still going. The static guidance stands in.
if [[ ! -x "${BIN}" ]]; then
  awk '!body && (/^<!--.*-->$/ || /^$/) { next } { body = 1; print }' "${GUIDANCE_FILE}" ||
    echo "[demarkus] reading ${GUIDANCE_FILE} failed; no guidance injected" >&2
  exit 0
fi

"${BIN}" provision if-configured 1>&2 || echo "[demarkus] provision exited $?; memory may be unavailable this session" >&2
"${BIN}" guidance --surface memory --guidance-file "${GUIDANCE_FILE}" "${GUIDANCE_ARGS[@]}" <<<"${PAYLOAD}" || { echo "[demarkus] guidance exited $?; no guidance injected" >&2; exit 0; }

#!/usr/bin/env bash
# SessionStart hook (knowledge): install or update the shared helper, then
# emit the session guidance it builds. Fails open.
set -uo pipefail
HOOK_DIR="$(cd "$(dirname "$0")" && pwd)"
SCRIPTS_DIR="${HOOK_DIR}/../scripts"
GUIDANCE_FILE="${HOOK_DIR}/../context/session-guidance.md"
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
# A consent brand passes its payload and a flag.
GUIDANCE_ARGS=(--format claude)
PAYLOAD=""
CONSENT=""
if grep -q '"consent_mode": "opt-in"' "${HOOK_DIR}/../context/brand.json" 2>/dev/null; then
  CONSENT=1
  [[ -t 0 ]] || IFS= read -r -t 2 -d '' PAYLOAD || true
  GUIDANCE_ARGS+=(--consent-brand)
fi

# A sandbox (Cowork) has no claude CLI and cannot see the host's ~/.demarkus:
# nothing downloads there, the static guidance stands in.
if [[ -x "${BIN}" ]] || command -v claude >/dev/null 2>&1; then
  bash "${SCRIPTS_DIR}/bootstrap.sh" >&2 || echo "[demarkus] bootstrap failed; gates and guidance may be unavailable this session" >&2
fi
if [[ ! -x "${BIN}" ]]; then
  [[ -z "${CONSENT}" ]] || echo "Knowledge writes are off this session: demarkus-plugin is missing, so consent cannot be checked and every write is refused."
  awk '!body && (/^<!--.*-->$/ || /^$/) { next } { body = 1; print }' "${GUIDANCE_FILE}" ||
    echo "[demarkus] reading ${GUIDANCE_FILE} failed; no guidance injected" >&2
  exit 0
fi
"${BIN}" guidance --surface knowledge --guidance-file "${GUIDANCE_FILE}" "${GUIDANCE_ARGS[@]}" <<<"${PAYLOAD}" || { echo "[demarkus] guidance exited $?; no guidance injected" >&2; exit 0; }

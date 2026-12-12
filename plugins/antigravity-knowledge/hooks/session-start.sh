#!/usr/bin/env bash
# SessionStart (knowledge): bootstrap the helper, then emit guidance.
set -uo pipefail
HOOK_DIR="$(cd "$(dirname "$0")" && pwd)"
GUIDANCE_FILE="${HOOK_DIR}/../context/session-guidance.md"
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
PAYLOAD=""
[[ -t 0 ]] || IFS= read -r -t 2 -d '' PAYLOAD || true

bash "${HOOK_DIR}/../scripts/bootstrap.sh" 1>&2 || echo "[demarkus] bootstrap failed; gates and guidance may be unavailable this session" >&2
out=""
if [[ -x "${BIN}" ]]; then
  out="$("${BIN}" guidance --surface knowledge --guidance-file "${GUIDANCE_FILE}" --format antigravity <<<"${PAYLOAD}")" ||
    { echo "[demarkus] guidance exited $?; no guidance injected" >&2; out=""; }
else
  # No binary: the static guidance stands in.
  out="$(bash "${HOOK_DIR}/static-guidance.sh" "${GUIDANCE_FILE}")" || echo "[demarkus] reading ${GUIDANCE_FILE} failed; no guidance injected" >&2
fi
[[ -n "${out}" ]] || out='{}'
printf '%s\n' "${out}"

#!/usr/bin/env bash
# PreToolUse consult-first check: denies a listed source, else {}.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
case "$0" in */*) here="${0%/*}" ;; *) here=. ;; esac
DEMARKUS_BRAND_FILE="${here}/../context/brand.json"
export DEMARKUS_BRAND_FILE
[ -s "${HOME}/.demarkus/plugin-knowledge.consult-first" ] ||
  { [ -f "${DEMARKUS_BRAND_FILE}" ] && grep -q '"consult_first": \[' "${DEMARKUS_BRAND_FILE}"; } || { echo '{}'; exit 0; }
out=""
if [ -x "${BIN}" ]; then
  out="$("${BIN}" gate --consult-first --format antigravity-pre)" || {
    echo "[demarkus] consult-first check failed (exit $?); call allowed" >&2
    out=""
  }
fi
case "${out}" in '{"decision":"deny"'*) ;; *) out='{}' ;; esac
printf '%s\n' "${out}"

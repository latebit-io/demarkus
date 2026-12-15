#!/usr/bin/env bash
# PreToolUse consult-first check: refuses a listed source, else silent.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
case "$0" in */*) here="${0%/*}" ;; *) here=. ;; esac
DEMARKUS_BRAND_FILE="${here}/../context/brand.json"
export DEMARKUS_BRAND_FILE
[ -s "${HOME}/.demarkus/plugin-knowledge.consult-first" ] ||
  { [ -f "${DEMARKUS_BRAND_FILE}" ] && grep -q '"consult_first": \[' "${DEMARKUS_BRAND_FILE}"; } || exit 0
[ -x "${BIN}" ] || exit 0
out="$("${BIN}" gate --consult-first --format claude-pre)" || {
  echo "[demarkus] consult-first check failed (exit $?); call allowed" >&2
  exit 0
}
case "${out}" in *'"permissionDecision":"deny"'*) printf '%s\n' "${out}" ;; esac

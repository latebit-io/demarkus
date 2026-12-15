#!/usr/bin/env bash
# PreToolUse recall-first check: refuses a session's first call, else silent.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
case "$0" in */*) here="${0%/*}" ;; *) here=. ;; esac
DEMARKUS_BRAND_FILE="${here}/../context/brand.json"
export DEMARKUS_BRAND_FILE
[ -x "${BIN}" ] || exit 0
out="$("${BIN}" gate --recall-first --format claude-pre)" || {
  echo "[demarkus] recall-first check failed (exit $?); call allowed" >&2
  exit 0
}
case "${out}" in *'"permissionDecision":"deny"'*) printf '%s\n' "${out}" ;; esac

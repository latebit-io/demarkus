#!/usr/bin/env bash
# PreToolUse recall-first check: denies a conversation's first call, else {}.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
case "$0" in */*) here="${0%/*}" ;; *) here=. ;; esac
DEMARKUS_BRAND_FILE="${here}/../context/brand.json"
export DEMARKUS_BRAND_FILE
out=""
if [ -x "${BIN}" ]; then
  out="$("${BIN}" gate --recall-first --format antigravity-pre)" || {
    echo "[demarkus] recall-first check failed (exit $?); call allowed" >&2
    out=""
  }
fi
case "${out}" in '{"decision":"deny"'*) ;; *) out='{}' ;; esac
printf '%s\n' "${out}"

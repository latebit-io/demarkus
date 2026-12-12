#!/usr/bin/env bash
# Stop: once per conversation, asks for a journal entry.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
out=""
if [ -x "${BIN}" ]; then
  out="$("${BIN}" nudge --event session-end --format antigravity)" || echo "[demarkus] session-end nudge exited $?" >&2
fi
[[ -n "${out}" ]] || out='{}'
printf '%s\n' "${out}"

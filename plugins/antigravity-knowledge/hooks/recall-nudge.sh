#!/usr/bin/env bash
# PreInvocation: recall reminder plus queued notes, as system messages.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
out=""
if [ -x "${BIN}" ]; then
  out="$("${BIN}" nudge --event recall --surface knowledge --format antigravity)" || echo "[demarkus] recall nudge exited $?" >&2
fi
[[ -n "${out}" ]] || out='{}'
printf '%s\n' "${out}"

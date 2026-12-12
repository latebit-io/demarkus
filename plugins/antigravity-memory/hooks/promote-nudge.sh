#!/usr/bin/env bash
# PostToolUse: an ADR publish queues the promote reminder.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
payload=""
[[ -t 0 ]] || IFS= read -r -d '' payload || true
out=""
if [[ -x "${BIN}" && "${payload}" == *mark_publish* ]]; then
  out="$("${BIN}" nudge --event promote --format antigravity <<<"${payload}")" || echo "[demarkus] promote nudge exited $?" >&2
fi
[[ -n "${out}" ]] || out='{}'
printf '%s\n' "${out}"

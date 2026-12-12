#!/usr/bin/env bash
# MCP launcher (memory): install, provision, then exec demarkus-plugin.
set -euo pipefail

SCRIPTS_DIR="$(cd "$(dirname "$0")" && pwd)"
BIN="${HOME}/.demarkus/bin/demarkus-plugin"

# killgroup signals $1 to process group $2, if still alive.
killgroup() {
  kill -0 -- "-$2" 2>/dev/null || return 0
  kill "-$1" -- "-$2" || echo "[demarkus] kill -$1 of process group $2 failed" >&2
}

# bounded runs "$@" off stdin, own group; kills after $1s.
bounded() {
  local secs="$1" rc=0 pid dog
  shift
  set -m
  "$@" </dev/null &
  pid=$!
  ( sleep "${secs}"; killgroup TERM "${pid}"; sleep 5; killgroup KILL "${pid}" ) </dev/null >/dev/null &
  dog=$!
  set +m
  wait "${pid}" || rc=$?
  killgroup TERM "${dog}"
  [[ "${rc}" -le 128 ]] || killgroup KILL "${pid}"
  return "${rc}"
}

bounded 300 bash "${SCRIPTS_DIR}/bootstrap.sh" 1>&2 || echo "[demarkus] bootstrap failed or timed out; trying the installed binary" >&2
[[ -x "${BIN}" ]] || { echo "[demarkus] ${BIN} not installed; run /soul-init in Antigravity, or in a terminal: bash \"${SCRIPTS_DIR}/bootstrap.sh\"" >&2; exit 1; }
bounded 300 "${BIN}" provision 1>&2 || echo "[demarkus] provision failed or timed out; mcp-serve will report what is missing" >&2

exec "${BIN}" "$@"

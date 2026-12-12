#!/usr/bin/env bash
# PreToolUse gate: deny, force_ask or {}; crash denies writes.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
# TERM after this many seconds; under the 20s hook timeout.
GATE_SECS=12
payload=""
[[ -t 0 ]] || IFS= read -r -d '' payload || true
# Only a demarkus tool reaches the gate.
[[ "${payload}" == *mark_* ]] || { echo '{}'; exit 0; }
# refuse denies a demarkus write, reason $1; passes others.
refuse() {
  if grep -Eq '"(ToolName|name)" *: *"(mcp_[^"]*_)?mark_(publish|append|archive|curate|promote|graph_publish)"' <<<"${payload}"; then
    printf '{"decision":"deny","reason":"%s"}\n' "$1"
  else
    echo '{}'
  fi
}
[ -x "${BIN}" ] || { echo "[demarkus] ${BIN} missing (bootstrap not run yet?); allowing the write" >&2; echo '{}'; exit 0; }
DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
export DEMARKUS_BRAND_FILE

# killgroup signals $1 to process group $2, if still alive.
killgroup() {
  kill -0 -- "-$2" 2>/dev/null || return 0
  kill "-$1" -- "-$2" || echo "[demarkus] kill -$1 of process group $2 failed" >&2
}

# bounded runs "$@" in its own group; kills after $1s.
timed_out=0
bounded() {
  local secs="$1" rc=0 pid dog start
  shift
  start=${SECONDS}
  set -m
  "$@" &
  pid=$!
  ( sleep "${secs}"; killgroup TERM "${pid}"; sleep 5; killgroup KILL "${pid}" ) </dev/null >/dev/null &
  dog=$!
  set +m
  wait "${pid}" || rc=$?
  killgroup TERM "${dog}"
  [[ "${rc}" -le 128 ]] || killgroup KILL "${pid}"
  (( SECONDS - start < secs )) || timed_out=1
  return "${rc}"
}

out="$(mktemp)" || { refuse "demarkus gate could not create a temp file; write blocked"; exit 0; }
trap 'rm -f "${out}"' EXIT
rc=0
bounded "${GATE_SECS}" "${BIN}" gate --format antigravity-pre >"${out}" <<<"${payload}" || rc=$?
if [[ "${rc}" -ne 0 ]]; then
  if [[ "${timed_out}" -eq 1 ]]; then
    echo "[demarkus] gate did not finish within ${GATE_SECS}s (exit ${rc})" >&2
    refuse "demarkus gate timed out; write blocked. Retry, or check the soul server"
  else
    echo "[demarkus] gate crashed (exit ${rc})" >&2
    refuse "demarkus gate crashed; write blocked. Retry, or reinstall demarkus-plugin"
  fi
  exit 0
fi
# Passes deny and force_ask only; anything else prints {}.
if grep -Eq '^\{"decision":"(deny|force_ask)"' "${out}"; then cat "${out}"; else echo '{}'; fi

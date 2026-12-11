#!/usr/bin/env bash
# stop adapter for the session-end journal nudge. Reads the sentinels
# mark-activity.sh left for this conversation and asks the binary whether to
# nudge; a nudge becomes a followup_message (Cursor auto-submits it, capped by
# loop_limit). Fires at most once per conversation. Fails open.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
export DEMARKUS_BRAND_FILE
[ -x "${BIN}" ] || exit 0

payload="$(cat)"
field() { printf '%s' "${payload}" | sed -n "s/.*\"$1\" *: *\"\([^\"]*\)\".*/\1/p" | head -1; }
[[ "$(field status)" == "completed" ]] || exit 0
cid="$(field conversation_id)"
[[ -n "${cid}" ]] || exit 0
cid="${cid//[^A-Za-z0-9_-]/_}"
dir="${TMPDIR:-/tmp}/demarkus-memory-cursor-${cid}"
[[ -d "${dir}" ]] || exit 0
[[ -e "${dir}/nudged" ]] && exit 0

changed=false; [[ -e "${dir}/changed" ]] && changed=true
journal_write=false; [[ -e "${dir}/journal-write" ]] && journal_write=true

status=0
# Sends {"conversation_id": cid} so nudge reads chat consent.
out="$(printf '{"conversation_id":"%s"}' "${cid}" | "${BIN}" nudge --event session-end --changed-files="${changed}" --journal-write="${journal_write}" --format cursor)" || status=$?
if [[ "${status}" -ne 0 ]]; then
  echo "[demarkus] session-end nudge failed (exit ${status}); skipping" >&2
  exit 0
fi
if [[ -n "${out}" ]]; then
  : > "${dir}/nudged"
  printf '%s\n' "${out}"
fi
exit 0

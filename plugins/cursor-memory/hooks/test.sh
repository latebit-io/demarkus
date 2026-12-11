#!/usr/bin/env bash
# Shim contract test: a fake demarkus-plugin records how each hook calls it.
# Run from anywhere: bash plugins/cursor-memory/hooks/test.sh
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
export HOME; HOME="$(mktemp -d)"
export TMPDIR="${HOME}/tmp"; mkdir -p "${TMPDIR}" "${HOME}/.demarkus/bin"
CALLS="${HOME}/calls"
cat > "${HOME}/.demarkus/bin/demarkus-plugin" <<FAKE
#!/usr/bin/env bash
printf '%s\n' "\$*" >> "${CALLS}"
in="\$(cat)"
case "\$1" in
  gate) [[ -z "\${FAKE_GATE_CRASH:-}" ]] || exit 3
        echo "brand=\${DEMARKUS_BRAND_FILE:-}" >> "${CALLS}"
        echo '{"permission":"allow","agent_message":"warned"}' ;;
  nudge) echo "nudge-stdin=\${in}" >> "${CALLS}"
         case "\$*" in *session-end*) echo '{"followup_message":"journal?"}' ;; *) echo '{"permission":"allow","agent_message":"promote?"}' ;; esac ;;
  guidance) echo "guidance-stdin=\${in}" >> "${CALLS}"
            echo '{"additional_context":"guidance"}' ;;
  consent) [[ -z "\${FAKE_CONSENT_CRASH:-}" ]] || exit 3
           echo "consent-brand=\${DEMARKUS_BRAND_FILE:-}" >> "${CALLS}"
           case "\$*" in *prompt*) echo '{"continue":true}' ;; *) echo '{"permission":"deny","user_message":"off"}' ;; esac ;;
  journal-write) [[ -z "\${FAKE_JOURNAL_CRASH:-}" ]] || exit 3
                 case "\$in" in *'"route":"today"'*|*'/journal/'*) exit 0 ;; *) exit 1 ;; esac ;;
esac
FAKE
chmod +x "${HOME}/.demarkus/bin/demarkus-plugin"
fail() { echo "FAIL: $*" >&2; exit 1; }

cid="11111111-2222-3333-4444-555555555555"
dir="${TMPDIR}/demarkus-memory-cursor-${cid}"

# stop with no activity: silent, no binary call
out="$(printf '{"hook_event_name":"stop","conversation_id":"%s","status":"completed","loop_count":0}' "$cid" | bash "${HERE}/stop-nudge.sh")"
[[ -z "${out}" ]] || fail "stop without activity should be silent: ${out}"
[[ ! -e "${CALLS}" ]] || fail "stop without activity must not call the binary"

# afterFileEdit + afterMCPExecution set sentinels
printf '{"hook_event_name":"afterFileEdit","conversation_id":"%s","file_path":"/x"}' "$cid" | bash "${HERE}/mark-activity.sh"
[[ -e "${dir}/changed" ]] || fail "afterFileEdit should mark changed"
printf '{"hook_event_name":"afterMCPExecution","conversation_id":"%s","tool_name":"mark_fetch","mcp_server_name":"demarkus-memory","tool_input":{"url":"/journal/2026-10-14.md"}}' "$cid" | bash "${HERE}/mark-activity.sh"
[[ ! -e "${dir}/journal-write" ]] || fail "mark_fetch must not mark journal-write"
printf '{"hook_event_name":"afterMCPExecution","conversation_id":"%s","tool_name":"mark_publish","mcp_server_name":"demarkus-memory","tool_input":{"url":"/plans/x.md"}}' "$cid" | bash "${HERE}/mark-activity.sh"
[[ ! -e "${dir}/journal-write" ]] || fail "a plan publish must not mark journal-write"
# The rule itself is tested in Go (nudge.JournalWriteCall); here only the wiring.
grep -q '^journal-write$' "${CALLS}" || fail "a mark write should ask the binary"
err="${HOME}/jw.err"
printf '{"hook_event_name":"afterMCPExecution","conversation_id":"%s","tool_name":"mark_append","tool_input":{"route":"today"}}' "$cid" | FAKE_JOURNAL_CRASH=1 bash "${HERE}/mark-activity.sh" 2>"${err}"
[[ ! -e "${dir}/journal-write" ]] || fail "a failed check must not mark journal-write"
grep -q 'journal-write check failed (exit 3)' "${err}" || fail "a failed check should log on stderr: $(cat "${err}")"
printf '{"hook_event_name":"afterMCPExecution","conversation_id":"%s","tool_name":"mark_publish","mcp_server_name":"demarkus-memory","tool_input":"{\\"url\\":\\"/p/journal/2026-10-14.md\\"}"}' "$cid" | bash "${HERE}/mark-activity.sh"
[[ -e "${dir}/journal-write" ]] || fail "a publish under journal/ (escaped tool_input) should mark journal-write"
rm -f "${dir}/journal-write"
printf '{"hook_event_name":"afterMCPExecution","conversation_id":"%s","tool_name":"mark_append","mcp_server_name":"demarkus-memory","tool_input":{"url":"/","route":"today"}}' "$cid" | bash "${HERE}/mark-activity.sh"
[[ -e "${dir}/journal-write" ]] || fail "mark_append route today should mark journal-write"
printf '{"hook_event_name":"afterFileEdit","conversation_id":"%s","file_path":"/y"}' "$cid" | bash "${HERE}/mark-activity.sh"
[[ ! -e "${dir}/journal-write" ]] || fail "an edit after the entry should clear journal-write"
printf '{"hook_event_name":"afterMCPExecution","conversation_id":"%s","tool_name":"mark_append","mcp_server_name":"demarkus-memory","tool_input":{"url":"/","route":"today"}}' "$cid" | bash "${HERE}/mark-activity.sh"

# stop: forwards both signals, emits followup once
out="$(printf '{"hook_event_name":"stop","conversation_id":"%s","status":"completed","loop_count":0}' "$cid" | bash "${HERE}/stop-nudge.sh")"
[[ "${out}" == '{"followup_message":"journal?"}' ]] || fail "stop should emit the followup: ${out}"
grep -q -- '--changed-files=true --journal-write=true --format cursor' "${CALLS}" || fail "stop passed wrong flags: $(cat "${CALLS}")"
out="$(printf '{"hook_event_name":"stop","conversation_id":"%s","status":"completed","loop_count":0}' "$cid" | bash "${HERE}/stop-nudge.sh")"
[[ -z "${out}" ]] || fail "second stop must be silent: ${out}"
out="$(printf '{"hook_event_name":"stop","conversation_id":"%s","status":"aborted","loop_count":0}' "$cid" | bash "${HERE}/stop-nudge.sh")"
[[ -z "${out}" ]] || fail "aborted stop must be silent"

# sessionEnd clears the sentinels
printf '{"hook_event_name":"sessionEnd","conversation_id":"%s","reason":"closed"}' "$cid" | bash "${HERE}/mark-activity.sh"
[[ ! -d "${dir}" ]] || fail "sessionEnd should clear the sentinel dir"

# gate + promote nudge pipe through with --format cursor
out="$(echo '{"hook_event_name":"beforeMCPExecution","tool_name":"mark_publish","mcp_server_name":"demarkus-memory","tool_input":{}}' | bash "${HERE}/gate.sh")"
[[ "${out}" == '{"permission":"allow","agent_message":"warned"}' ]] || fail "gate output: ${out}"
grep -q '^gate --format cursor$' "${CALLS}" || fail "gate flags wrong"
grep -q "^brand=${HERE}/../context/brand.json$" "${CALLS}" || fail "gate not pointed at the brand file: $(cat "${CALLS}")"
out="$(echo '{"hook_event_name":"beforeMCPExecution","tool_name":"mark_publish"}' | bash "${HERE}/promote-nudge.sh")"
[[ "${out}" == '{"permission":"allow","agent_message":"promote?"}' ]] || fail "promote output: ${out}"
grep -q '^nudge --event promote --format cursor$' "${CALLS}" || fail "promote flags wrong"

# stop-nudge hands the binary the chat id
grep -q "^nudge-stdin={\"conversation_id\":\"${cid}\"}$" "${CALLS}" || fail "session-end nudge not given the chat id: $(grep nudge-stdin "${CALLS}")"

# consent hooks pass through with the brand file
out="$(echo '{"conversation_id":"c","tool_name":"mark_fetch"}' | bash "${HERE}/consent.sh")"
[[ "${out}" == '{"permission":"deny","user_message":"off"}' ]] || fail "consent output: ${out}"
grep -q '^consent --format cursor$' "${CALLS}" || fail "consent flags wrong"
grep -q "^consent-brand=${HERE}/../context/brand.json$" "${CALLS}" || fail "consent not pointed at the brand file"
out="$(echo '{"conversation_id":"c","prompt":"hi"}' | bash "${HERE}/consent-prompt.sh")"
[[ "${out}" == '{"continue":true}' ]] || fail "consent-prompt output: ${out}"
grep -q '^consent --event prompt --format cursor$' "${CALLS}" || fail "consent-prompt flags wrong"
rc=0
echo '{}' | FAKE_CONSENT_CRASH=1 bash "${HERE}/consent.sh" >/dev/null 2>&1 || rc=$?
[[ "${rc}" -eq 2 ]] || fail "consent should exit 2 when the binary crashes, got ${rc}"
out="$(echo '{}' | FAKE_CONSENT_CRASH=1 bash "${HERE}/consent-prompt.sh" 2>/dev/null)" || fail "consent-prompt exited non-zero on a crash"
[[ "${out}" == '{"continue":true}' ]] || fail "consent-prompt should pass the prompt on a crash: ${out}"

# a consent brand's session start passes the payload
brand="${HOME}/brand"
mkdir -p "${brand}/scripts" "${brand}/context"
cp -R "${HERE}" "${brand}/hooks"
printf '#!/usr/bin/env bash\nexit 0\n' > "${brand}/scripts/bootstrap.sh"
echo '{"plugin_name": "acme-brain", "consent_mode": "opt-in"}' > "${brand}/context/brand.json"
out="$(echo '{"conversation_id":"c9","hook_event_name":"sessionStart"}' | bash "${brand}/hooks/session-start.sh")"
[[ "${out}" == '{"additional_context":"guidance"}' ]] || fail "consent session start output: ${out}"
grep -q -- '^guidance --surface memory --guidance-file .* --format cursor --consent-brand$' "${CALLS}" || fail "consent session start flags: $(grep '^guidance' "${CALLS}")"
grep -q '^guidance-stdin={"conversation_id":"c9","hook_event_name":"sessionStart"}$' "${CALLS}" || fail "consent session start payload: $(grep guidance-stdin "${CALLS}")"

# a crashing binary denies: exit 2, diagnostic on stderr
err="${HOME}/gate.err"
rc=0
echo '{"hook_event_name":"beforeMCPExecution","tool_name":"mark_publish"}' | FAKE_GATE_CRASH=1 bash "${HERE}/gate.sh" >/dev/null 2>"${err}" || rc=$?
[[ "${rc}" -eq 2 ]] || fail "gate should exit 2 when the binary crashes, got ${rc}"
grep -q 'gate crashed (exit 3)' "${err}" || fail "gate should log the crash on stderr: $(cat "${err}")"

# every shim fails open without the binary; the failClosed gate says allow out loud
rm "${HOME}/.demarkus/bin/demarkus-plugin"
out="$(echo '{"hook_event_name":"beforeMCPExecution","tool_name":"mark_publish"}' | bash "${HERE}/gate.sh" 2>/dev/null)" || fail "gate exited non-zero without the binary"
[[ "${out}" == '{"permission":"allow"}' ]] || fail "gate should print an explicit allow without the binary: ${out}"
rc=0
echo '{}' | bash "${HERE}/consent.sh" >/dev/null 2>&1 || rc=$?
[[ "${rc}" -eq 2 ]] || fail "consent should deny without the binary, got ${rc}"
out="$(echo '{}' | bash "${HERE}/consent-prompt.sh")"
[[ "${out}" == '{"continue":true}' ]] || fail "consent-prompt should pass without the binary: ${out}"
for s in promote-nudge stop-nudge; do
  out="$(echo '{"hook_event_name":"x","conversation_id":"c","status":"completed"}' | bash "${HERE}/${s}.sh")" || fail "${s} exited non-zero without the binary"
  [[ -z "${out}" ]] || fail "${s} should be silent without the binary"
done
echo "cursor-memory hooks: OK"

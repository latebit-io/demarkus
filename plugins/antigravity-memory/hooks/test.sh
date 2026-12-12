#!/usr/bin/env bash
# Shim contract test: a fake demarkus-plugin records each call.
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
export HOME; HOME="$(mktemp -d)"
trap 'rm -rf "${HOME}"' EXIT
mkdir -p "${HOME}/.demarkus/bin"
CALLS="${HOME}/calls"
FAKE="${HOME}/.demarkus/bin/demarkus-plugin"
cat > "${FAKE}" <<FAKEBIN
#!/usr/bin/env bash
printf '%s\n' "\$*" >> "${CALLS}"
in="\$(cat)"
echo "stdin=\${in}" >> "${CALLS}"
[[ -z "\${FAKE_CRASH:-}" ]] || exit 3
[[ -z "\${FAKE_SILENT:-}" ]] || exit 0
[[ -z "\${FAKE_SLOW:-}" ]] || exec sleep 30
[[ -z "\${FAKE_ALLOW:-}" ]] || { echo '{"decision":"allow"}'; exit 0; }
[[ -z "\${FAKE_DECISION:-}" ]] || { echo "{\"decision\":\"\${FAKE_DECISION}\"}"; exit 0; }
case "\$1" in
  gate) case "\$*" in *pre*) echo '{"decision":"deny","reason":"r"}' ;; esac ;;
  nudge) case "\$*" in *session-end*) echo '{"decision":"continue","reason":"journal?"}' ;;
                       *recall*) echo '{"injectSteps":[{"systemMessage":{"systemMessage":"n"}}]}' ;; esac ;;
  guidance) echo '{"injectSteps":[{"systemMessage":{"systemMessage":"g"}}]}' ;;
esac
FAKEBIN
chmod +x "${FAKE}"
fail() { echo "FAIL: $*" >&2; exit 1; }
# run prints shim $1's stdout for payload $2.
run() { printf '%s' "$2" | bash "${HERE}/$1.sh" 2>"${HOME}/err"; }
payload='{"conversationId":"c1","hookEventName":"PreToolUse","toolCall":{"name":"call_mcp_tool","args":{"ServerName":"s","ToolName":"mark_publish"}}}'
other='{"conversationId":"c1","toolCall":{"name":"call_mcp_tool","args":{"ServerName":"github","ToolName":"delete_repo"}}}'
eager='{"conversationId":"c1","toolCall":{"name":"mcp_s_mark_append","args":{}}}'

# Each shim passes the payload and its flags through.
[[ "$(run gate-pre "${payload}")" == '{"decision":"deny","reason":"r"}' ]] || fail "gate-pre output"
grep -q '^gate --format antigravity-pre$' "${CALLS}" || fail "gate-pre flags: $(cat "${CALLS}")"
grep -qF "stdin=${payload}" "${CALLS}" || fail "gate-pre payload not piped"
[[ "$(run gate-post "${payload}")" == '{}' ]] || fail "silent gate-post must print {}"
grep -q '^gate --format antigravity-post$' "${CALLS}" || fail "gate-post flags"
[[ "$(run promote-nudge "${payload}")" == '{}' ]] || fail "silent promote nudge must print {}"
grep -q '^nudge --event promote --format antigravity$' "${CALLS}" || fail "promote flags"
[[ "$(run recall-nudge '{"invocationNum":0}')" == '{"injectSteps":[{"systemMessage":{"systemMessage":"n"}}]}' ]] || fail "recall output"
grep -q '^nudge --event recall --surface memory --format antigravity$' "${CALLS}" || fail "recall flags"
[[ "$(run session-journal-nudge '{"hookEventName":"Stop"}')" == '{"decision":"continue","reason":"journal?"}' ]] || fail "stop output"
grep -q '^nudge --event session-end --format antigravity$' "${CALLS}" || fail "stop flags"

# Session start bootstraps, provisions, then pipes the payload to guidance.
plugin="${HOME}/plugin"
mkdir -p "${plugin}/scripts" "${plugin}/context"
cp -R "${HERE}" "${plugin}/hooks"
printf '#!/usr/bin/env bash\necho bootstrapped >> "%s"\n' "${CALLS}" > "${plugin}/scripts/bootstrap.sh"
out="$(echo '{"conversationId":"c9","cwd":"/w"}' | bash "${plugin}/hooks/session-start.sh" 2>/dev/null)"
[[ "${out}" == '{"injectSteps":[{"systemMessage":{"systemMessage":"g"}}]}' ]] || fail "session start output: ${out}"
grep -q '^bootstrapped$' "${CALLS}" || fail "session start skipped bootstrap"
grep -q '^provision if-configured$' "${CALLS}" || fail "session start skipped provision"
grep -q -- "^guidance --surface memory --guidance-file ${plugin}/hooks/../context/session-guidance.md --format antigravity$" "${CALLS}" || fail "guidance flags: $(grep '^guidance' "${CALLS}")"
grep -qF 'stdin={"conversationId":"c9","cwd":"/w"}' "${CALLS}" || fail "guidance payload not piped"

# Crash or hang denies; other shims print {}.
out="$(FAKE_CRASH=1 run gate-pre "${payload}")"
[[ "${out}" == '{"decision":"deny","reason":"demarkus gate crashed; write blocked. Retry, or reinstall demarkus-plugin"}' ]] || fail "gate crash: ${out}"
grep -q 'gate crashed (exit 3)' "${HOME}/err" || fail "gate crash not logged"
[[ "$(FAKE_SILENT=1 run gate-pre "${payload}")" == '{}' ]] || fail "silent gate-pre must print {}"
[[ "$(FAKE_ALLOW=1 run gate-pre "${payload}")" == '{}' ]] || fail "an allow must not pass through"
[[ "$(FAKE_DECISION=force_ask run gate-pre "${payload}")" == '{"decision":"force_ask"}' ]] || fail "force_ask must pass through"
[[ "$(FAKE_DECISION=ask run gate-pre "${payload}")" == '{}' ]] || fail "a plain ask must not pass through"
[[ "$(FAKE_CRASH=1 run gate-pre "${other}")" == '{}' ]] || fail "a crash must not block other servers"
[[ "$(FAKE_CRASH=1 run gate-pre "${eager}")" == *'"decision":"deny"'* ]] || fail "a crash must deny an eager write"
gate_secs="$(sed -n 's/^GATE_SECS=//p' "${HERE}/gate-pre.sh")"
hook_secs="$(jq -r '.. | objects | select(.command? == "bash ./hooks/gate-pre.sh") | .timeout' "${HERE}/../hooks.json")"
(( gate_secs + 5 < hook_secs )) || fail "gate kill at ${gate_secs}s + 5s grace must end before the ${hook_secs}s hook timeout"
sed -i.bak 's/^GATE_SECS=12$/GATE_SECS=1/' "${plugin}/hooks/gate-pre.sh"
out="$(printf '%s' "${payload}" | FAKE_SLOW=1 bash "${plugin}/hooks/gate-pre.sh" 2>/dev/null)"
[[ "${out}" == *'gate timed out; write blocked'* ]] || fail "gate hang: ${out}"
for s in gate-post promote-nudge recall-nudge session-journal-nudge; do
  out="$(FAKE_CRASH=1 run "${s}" '{}')" || fail "${s} exited non-zero on a crash"
  [[ "${out}" == '{}' ]] || fail "${s} on a crash: ${out}"
done

# Without the binary every shim passes: {} on stdout.
rm "${FAKE}"
printf '#!/usr/bin/env bash\nexit 0\n' > "${plugin}/scripts/bootstrap.sh"
for s in gate-pre gate-post promote-nudge recall-nudge session-journal-nudge; do
  out="$(run "${s}" "${payload}")" || fail "${s} exited non-zero without the binary"
  [[ "${out}" == '{}' ]] || fail "${s} without the binary: ${out}"
done
printf '<!-- marker -->\n\n# G\nsay "hi"\tback\\slash\n' > "${plugin}/context/session-guidance.md"
out="$(echo '{}' | bash "${plugin}/hooks/session-start.sh" 2>/dev/null)"
[[ "${out}" == '{"injectSteps":[{"systemMessage":{"systemMessage":"# G\nsay \"hi\"\tback\\slash"}}]}' ]] || fail "session start without the binary: ${out}"
echo "antigravity-memory hooks: OK"

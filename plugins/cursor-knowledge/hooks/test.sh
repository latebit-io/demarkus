#!/usr/bin/env bash
# Shim contract test: a fake demarkus-plugin records how each hook calls it.
# Run from anywhere: bash plugins/cursor-knowledge/hooks/test.sh
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
export HOME; HOME="$(mktemp -d)"
mkdir -p "${HOME}/.demarkus/bin"
CALLS="${HOME}/calls"
PIN="$(sed -nE 's/^TOOLS_VERSION="([^"]+)".*/\1/p' "${HERE}/../scripts/bootstrap.sh")"
[[ -n "${PIN}" ]] || { echo "FAIL: no TOOLS_VERSION pin in bootstrap.sh" >&2; exit 1; }
cat > "${HOME}/.demarkus/bin/demarkus-plugin" <<FAKE
#!/usr/bin/env bash
printf '%s\n' "\$*" >> "${CALLS}"
in="\$(cat)"
case "\$1" in
  version) echo "${PIN}" ;;
  gate) [[ -z "\${FAKE_GATE_CRASH:-}" ]] || exit 3
        echo "brand=\${DEMARKUS_BRAND_FILE:-}" >> "${CALLS}"
        echo '{"permission":"deny","user_message":"tags","agent_message":"tags"}' ;;
  guidance) echo "guidance-stdin=\${in}" >> "${CALLS}"
            echo '{"additional_context":"guidance"}' ;;
  consent) echo "consent-brand=\${DEMARKUS_BRAND_FILE:-}" >> "${CALLS}"
           case "\$*" in *prompt*) echo '{"continue":true}' ;; *) echo '{"permission":"deny","user_message":"read-only"}' ;; esac ;;
esac
FAKE
chmod +x "${HOME}/.demarkus/bin/demarkus-plugin"
fail() { echo "FAIL: $*" >&2; exit 1; }

# gate pipes through with --format cursor and prints the binary's verdict
out="$(echo '{"hook_event_name":"beforeMCPExecution","tool_name":"mark_publish","mcp_server_name":"acme","tool_input":{}}' | bash "${HERE}/gate.sh")"
[[ "${out}" == '{"permission":"deny","user_message":"tags","agent_message":"tags"}' ]] || fail "gate output: ${out}"
grep -q '^gate --format cursor$' "${CALLS}" || fail "gate flags wrong: $(cat "${CALLS}")"
grep -q "^brand=${HERE}/../context/brand.json$" "${CALLS}" || fail "gate not pointed at the brand file: $(cat "${CALLS}")"

# session-start: bootstrap is skipped when the binary exists; guidance is emitted on stdout only
out="$(echo '{"hook_event_name":"sessionStart","conversation_id":"c"}' | bash "${HERE}/session-start.sh" 2>/dev/null)"
[[ "${out}" == '{"additional_context":"guidance"}' ]] || fail "session-start output: ${out}"
grep -q -- "^guidance --surface knowledge --guidance-file ${HERE}/../context/session-guidance.md --format cursor$" "${CALLS}" || fail "guidance flags wrong: $(cat "${CALLS}")"

# consent hooks pass through with the brand file
out="$(echo '{"conversation_id":"c","tool_name":"mark_publish"}' | bash "${HERE}/consent.sh")"
[[ "${out}" == '{"permission":"deny","user_message":"read-only"}' ]] || fail "consent output: ${out}"
grep -q '^consent --format cursor$' "${CALLS}" || fail "consent flags wrong"
grep -q "^consent-brand=${HERE}/../context/brand.json$" "${CALLS}" || fail "consent not pointed at the brand file"
out="$(echo '{"conversation_id":"c","prompt":"hi"}' | bash "${HERE}/consent-prompt.sh")"
[[ "${out}" == '{"continue":true}' ]] || fail "consent-prompt output: ${out}"

# a consent brand's session start passes the payload
brand="${HOME}/brand"
mkdir -p "${brand}/context"
cp -R "${HERE}" "${brand}/hooks"
cp -R "${HERE}/../scripts" "${brand}/scripts"
echo '{"plugin_name": "acme-knowledge", "consent_mode": "opt-in"}' > "${brand}/context/brand.json"
out="$(echo '{"conversation_id":"c9"}' | bash "${brand}/hooks/session-start.sh" 2>/dev/null)"
[[ "${out}" == '{"additional_context":"guidance"}' ]] || fail "consent session start output: ${out}"
grep -q -- '^guidance --surface knowledge --guidance-file .* --format cursor --consent-brand$' "${CALLS}" || fail "consent session start flags: $(grep '^guidance' "${CALLS}")"
grep -q '^guidance-stdin={"conversation_id":"c9"}$' "${CALLS}" || fail "consent session start payload: $(grep guidance-stdin "${CALLS}")"

# a crashing binary denies: exit 2, diagnostic on stderr
err="${HOME}/gate.err"
rc=0
echo '{"hook_event_name":"beforeMCPExecution","tool_name":"mark_publish"}' | FAKE_GATE_CRASH=1 bash "${HERE}/gate.sh" >/dev/null 2>"${err}" || rc=$?
[[ "${rc}" -eq 2 ]] || fail "gate should exit 2 when the binary crashes, got ${rc}"
grep -q 'gate crashed (exit 3)' "${err}" || fail "gate should log the crash on stderr: $(cat "${err}")"

# gate fails open without the binary: explicit allow, diagnostic on stderr
rm "${HOME}/.demarkus/bin/demarkus-plugin"
out="$(echo '{"hook_event_name":"beforeMCPExecution","tool_name":"mark_publish"}' | bash "${HERE}/gate.sh" 2>"${err}")" || fail "gate exited non-zero without the binary"
[[ "${out}" == '{"permission":"allow"}' ]] || fail "gate should print an explicit allow without the binary: ${out}"
grep -q 'demarkus-plugin missing' "${err}" || fail "gate should log the missing binary on stderr: $(cat "${err}")"
rc=0
echo '{}' | bash "${HERE}/consent.sh" >/dev/null 2>&1 || rc=$?
[[ "${rc}" -eq 2 ]] || fail "consent should deny without the binary, got ${rc}"
out="$(echo '{}' | bash "${HERE}/consent-prompt.sh")"
[[ "${out}" == '{"continue":true}' ]] || fail "consent-prompt should pass without the binary: ${out}"
echo "cursor-knowledge hooks: OK"

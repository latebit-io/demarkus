#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
root="$PWD"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
(cd tools && go build -o bin/codex-test-plugin ./demarkus-plugin)
export HOME="$tmp/test home" TMPDIR="$tmp"
state="$HOME/.demarkus"
helper="$state/bin/demarkus-plugin"
history="$tmp/history.jsonl"
mkdir -p "$state/bin"
ln -s "$root/tools/bin/codex-test-plugin" "$helper-codex"
touch "$history" "$state/plugin-memory.conf"
for surface in memory knowledge; do
  name="demarkus-$surface"
  plugin=$(jq -er --arg name "$name" '.plugins[] | select(.name==$name) | .source.path' .agents/plugins/marketplace.json)
  cp -R "$plugin" "$HOME/$surface"
  jq -e --arg name "$name" '.name==$name and .skills=="./skills/" and .hooks=="./hooks/hooks.json"' "$HOME/$surface/.codex-plugin/plugin.json" >/dev/null
  [[ -d $HOME/$surface/skills ]]
  [[ -z $(find "$HOME/$surface" -name '*.py') ]]
done

cat > "$helper" <<'STUB'
#!/usr/bin/env bash
set -eu
case "$1" in
  version) echo 999.0.0 ;;
  provision|mcp-serve) echo "$1" >> "$HOME/start" ;;
  codex) exit 1 ;;
  *) exit 2 ;;
esac
STUB
chmod +x "$helper"
export PLUGIN_ROOT="$HOME/memory"

codex_hook() {
  local event=$1 fields=$2 cmd payload matcher
  cmd=$(jq -er --arg e "$event" '.hooks[$e][0].hooks[0].command' "$PLUGIN_ROOT/hooks/hooks.json")
  payload=$(jq -cn --arg e "$event" --arg cwd "$root" --arg history "$history" --argjson input "$fields" \
    '{hook_event_name:$e,cwd:$cwd,session_id:"codex-test",transcript_path:$history}+$input')
  matcher=$(jq -r --arg e "$event" '.hooks[$e][0].matcher // ""' "$PLUGIN_ROOT/hooks/hooks.json")
  if [[ -n $matcher ]]; then
    [[ $(jq -r .tool_name <<< "$fields") =~ $matcher ]] || return 1
  fi
  bash -c "$cmd" <<< "$payload"
}

record_item() {
  jq -cn --argjson item "$1" '{type:"event_msg",payload:{type:"item_completed",item:$item}}' >> "$history"
}

expect_silence() {
  local output
  output=$(codex_hook "$@")
  [[ -z $output ]]
}

launch=$(jq -er '.mcpServers["demarkus-memory"] | select(.command=="bash" and .args[0]=="-c") | .args[1]' "$PLUGIN_ROOT/mcp.json")
bash -c "$launch"
printf '%s\tgone\n' "$root" > "$state/project-souls"
printf 'SOUL_DIR=/no/such/dir\nPORT=6310\nMODE=default\n' > "$state/plugin-memory.conf"
codex_hook SessionStart '{}' | jq -e '.hookSpecificOutput.additionalContext |
  contains("$demarkus-memory:soul-join or rebind with $demarkus-memory:soul-default") and
  (split("\n\n# ")[0] | contains("$demarkus-memory:soul-status"))' >/dev/null
PLUGIN_ROOT="$HOME/knowledge"
codex_hook SessionStart '{}' | jq -e '[.systemMessage,.hookSpecificOutput.additionalContext] |
  all(contains("$demarkus-knowledge:knowledge-join <broker-url>"))' >/dev/null
[[ $(cat "$HOME/start") == $'mcp-serve\nprovision' ]]
echo team > "$state/knowledge-systems"
for surface in memory knowledge; do
  PLUGIN_ROOT="$HOME/$surface"
  codex_hook UserPromptSubmit '{"prompt":"What did we decide?"}' | grep -q mark_lookup
done
export DEMARKUS_KNOWLEDGE_STRICTNESS=block
call='{"tool_name":"mcp__team__mark_publish","tool_input":{"url":"/doc.md"}}'
codex_hook PreToolUse "$call" | jq -e '.hookSpecificOutput | .permissionDecision=="deny" and (.permissionDecisionReason|contains("tags"))' >/dev/null
PLUGIN_ROOT="$HOME/memory"
call='{"tool_name":"mcp__demarkus_memory__mark_publish","tool_input":{"url":"/doc.md"}}'
codex_hook PreToolUse "$call" | grep -q deny
: > "$state/project-souls"
expect_silence PreToolUse "$call"
codex_hook PostToolUse "$call" | grep -q tags
tagged=$(jq -c '.tool_input.metadata={tags:"topic"}' <<< "$call")
retained=$(jq -c '.tool_input.metadata.retention=1' <<< "$tagged")
codex_hook PreToolUse "$retained" | jq -e '.hookSpecificOutput | .permissionDecision=="deny" and .updatedInput==null and (.permissionDecisionReason|contains("retention"))' >/dev/null
rc=0
codex_hook PreToolUse '{"tool_name":"mcp__team__mark_publish","tool_input":null}' 2>"$tmp/error" || rc=$?
[[ $rc == 2 ]]
grep -q 'missing MCP' "$tmp/error"
history="$tmp/missing" codex_hook PreToolUse "$tagged" | grep -q deny
history="" codex_hook PreToolUse "$tagged" | grep -q 'missing transcript path'
history="" DEMARKUS_TAINT_STRICTNESS=off expect_silence PreToolUse "$tagged"
export DEMARKUS_TAINT_STRICTNESS=ask
record_item '{"type":"UserMessage","content":[{"type":"WebSearch"}]}'
expect_silence PreToolUse "$tagged"
record_item '{"type":"Extension","kind":"web.search"}'
codex_hook PreToolUse "$tagged" | jq -e '.hookSpecificOutput | .permissionDecision=="deny" and .updatedInput==null and (.permissionDecisionReason|contains("WebSearch"))' >/dev/null
: > "$history"
adr=$(jq -c '.tool_input.url="/project/adr/example.md"' <<< "$tagged")
failed=$(jq -c '.tool_response.isError=true' <<< "$adr")
expect_silence PostToolUse "$failed"
codex_hook PostToolUse "$adr" | grep -Fq '$demarkus-memory:promote'
record_item '{"type":"FileChange","status":"completed","changes":{"README.md":{}}}'
record_item '{"type":"McpToolCall","status":"completed","server":"demarkus-memory","tool":"mark_append","arguments":{"route":"today"}}'
expect_silence Stop '{}'
record_item '{"type":"FileChange","status":"completed","changes":{"README.md":{}}}'
expect_silence Stop '{"stop_hook_active":true}'
codex_hook Stop '{}' | grep -Fq '$demarkus-memory:soul-journal'
expect_silence Stop '{}'
echo "PASS Codex memory and knowledge hooks"

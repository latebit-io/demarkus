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
touch "$history"
for surface in memory knowledge; do
  name="demarkus-$surface"
  plugin=$(jq -er --arg name "$name" '.plugins[] | select(.name==$name) | .source.path' .agents/plugins/marketplace.json)
  cp -R "$plugin" "$HOME/$surface"
  jq -e --arg name "$name" '.name==$name and .skills=="./skills/" and .hooks=="./hooks/hooks.json"' "$HOME/$surface/.codex-plugin/plugin.json" >/dev/null
  [[ -d $HOME/$surface/skills ]]
  [[ -z $(find "$HOME/$surface" -name '*.py') ]]
done

mkdir "$tmp/release"
cat > "$tmp/release/demarkus-plugin" <<'STUB'
#!/usr/bin/env bash
set -eu
case "$1" in
  version) echo 999.0.0 ;;
  provision)
    echo "$1" >> "$HOME/start"
    exit "${provision_exit:-0}" ;;
  hook) [[ $2 == supported ]] ;;
  launch)
    echo "$*" >> "$HOME/start"
    if [[ -n ${request:-} ]]; then
      IFS= read -r message
      [[ $message == "$request" ]]
      echo "ready"
    fi ;;
  codex) exit 1 ;;
  *) exit 2 ;;
esac
STUB
cat > "$tmp/release/curl" <<'STUB'
#!/usr/bin/env bash
set -eu
[[ -z ${offline:-} ]] || exit 7
echo curl >> "$HOME/downloads"
while [[ $1 != -o ]]; do shift; done
case "$2" in
  *.tar.gz) tar -C "$TMPDIR/release" -czf "$2" demarkus-plugin ;;
  */sums)
    cd "$(dirname "$2")"
    if [[ -n ${corrupt:-} ]]; then
      printf 'bad  %s\n' demarkus-plugin_*.tar.gz > sums
      exit 0
    fi
    if command -v sha256sum >/dev/null; then
      sha256sum demarkus-plugin_*.tar.gz > sums
    else
      shasum -a 256 demarkus-plugin_*.tar.gz > sums
    fi ;;
  *) exit 1 ;;
esac
STUB
cat > "$tmp/release/codex" <<'STUB'
#!/usr/bin/env bash
set -eu
[[ $* == "plugin add demarkus-memory@demarkus" ]]
[[ -x $HOME/.demarkus/bin/demarkus-plugin ]]
echo activated >> "$HOME/start"
STUB
chmod +x "$tmp/release/"*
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

server=$(jq -ce '.mcpServers["demarkus-memory"] | select(.command=="bash" and .cwd=="." and .args[0]=="./hooks/run.sh")' "$PLUGIN_ROOT/mcp.json")
launch=$(jq -er '[.command, .args[]] | @sh' <<<"$server")
deadline=$(jq -er '.startup_timeout_sec' <<<"$server")
step=$(sed -n 's/^setup_timeout=//p' "$PLUGIN_ROOT/hooks/run.sh")
[[ $step =~ ^[0-9]+$ ]]
(( step >= 300 && deadline > 2 * (step + 5) ))

launch_mcp() (
  cd "$PLUGIN_ROOT"
  unset PLUGIN_ROOT
  PATH="$tmp/release:$PATH" bash -c "$launch"
)

cancel_launch() {
  local dir="$tmp/cancel" pid status=0 child retry
  mkdir "$dir"
  cat > "$dir/curl" <<'STUB'
#!/usr/bin/env bash
echo "$PPID $$" > "$HOME/downloading"
exec /bin/sleep 15
STUB
  cat > "$dir/sleep" <<'STUB'
#!/usr/bin/env bash
if [[ $1 == 300 ]]; then echo "$PPID $$" > "$HOME/watching"; fi
exec /bin/sleep "$@"
STUB
  chmod +x "$dir/"*
  PATH="$dir:$PATH" bash "$PLUGIN_ROOT/hooks/run.sh" codex memory mcp-serve >"$tmp/out" 2>"$tmp/error" &
  pid=$!
  for retry in {1..100}; do
    [[ -s $HOME/downloading && -s $HOME/watching ]] && break
    sleep 0.05
  done
  kill -TERM "$pid"
  wait "$pid" || status=$?
  [[ $status == 143 && ! -s $tmp/out && ! -e $helper ]]
  [[ -s $HOME/downloading && -s $HOME/watching ]]
  for child in $(cat "$HOME/downloading" "$HOME/watching"); do
    if kill -0 "$child" 2>/dev/null; then
      echo "Canceled launcher left process $child running" >&2
      exit 1
    fi
  done
}
cancel_launch

rc=0
corrupt=1 launch_mcp >"$tmp/out" 2>"$tmp/error" || rc=$?
[[ $rc == 1 && ! -e $helper && ! -e $HOME/start && ! -s $tmp/out ]]
grep -q 'checksum mismatch' "$tmp/error"
grep -q 'Helper missing' "$tmp/error"
: > "$HOME/downloads"
export request='{"method":"initialize"}'
launch_mcp <<<"$request" >"$tmp/out" 2>"$tmp/error"
[[ $(cat "$tmp/out") == ready && $(cat "$HOME/start") == launch ]]
[[ $(cat "$HOME/downloads") == $'curl\ncurl' ]]
if grep -q 'Terminated' "$tmp/error"; then cat "$tmp/error" >&2; exit 1; fi
: > "$HOME/start"
offline=1 launch_mcp <<<"$request" >"$tmp/out" 2>"$tmp/error"
[[ $(cat "$tmp/out") == ready && $(cat "$HOME/start") == launch ]]
unset request
: > "$HOME/start"
PATH="$tmp/release:$PATH" bash "$PLUGIN_ROOT/scripts/install.sh" >"$tmp/out"
[[ $(cat "$HOME/start") == $'provision\nactivated' ]]
rc=0
PATH="$tmp/release:$PATH" provision_exit=1 bash "$PLUGIN_ROOT/scripts/install.sh" >"$tmp/out" || rc=$?
[[ $rc == 1 && $(tail -1 "$HOME/start") == provision ]]
mv "$helper" "$tmp/shared"
ln -s "$root/tools/bin/codex-test-plugin" "$helper-codex"
printf 'SOUL_DIR=/no/such/dir\nPORT=6310\nMODE=default\n' > "$state/plugin-memory.conf"
printf '#!/bin/bash\n[[ $1 == -host ]] && echo fallback >> "$HOME/start"\n' > "$state/bin/demarkus-mcp"
chmod +x "$state/bin/demarkus-mcp"
HTTPS_PROXY=http://127.0.0.1:1 NO_PROXY="" offline=1 launch_mcp 2>"$tmp/error"
grep -q 'Provisioning failed' "$tmp/error"
[[ $(tail -1 "$HOME/start") == fallback ]]
mv "$tmp/shared" "$helper"
: > "$HOME/start"
codex_hook UserPromptSubmit '{}' >/dev/null
cat > "$helper" <<'STUB'
#!/usr/bin/env bash
set -eu
case $1 in
  version) echo 0.0.1 ;;
  hook|launch) exit 1 ;;
  codex) [[ $2 == supported ]] || echo legacy-hook >> "$HOME/start" ;;
  provision) echo legacy-provision >> "$HOME/start" ;;
  mcp-serve) echo legacy-launch >> "$HOME/start" ;;
esac
STUB
legacy_start() {
  : >"$HOME/start"
  offline=1 launch_mcp 2>"$tmp/error"
  PATH="$tmp/release:$PATH" offline=1 codex_hook SessionStart '{}' 2>"$tmp/error"
  [[ $(cat "$HOME/start") == $'legacy-provision\nlegacy-launch\nlegacy-provision\nlegacy-hook' ]]
}
legacy_start
mv "$helper-codex" "$tmp/backup-codex"
mv "$helper" "$helper-codex"
legacy_start
mv "$helper-codex" "$helper"
mv "$tmp/backup-codex" "$helper-codex"
export real="$root/tools/bin/codex-test-plugin"
export HTTPS_PROXY=http://127.0.0.1:1 NO_PROXY=""
cat > "$helper" <<'STUB'
#!/usr/bin/env bash
set -eu
if [[ $1 == version ]]; then echo 999.0.0; exit; fi
echo "$*" >> "$HOME/start"
exec "$real" "$@"
STUB
chmod +x "$helper"
offline=1 launch_mcp > "$tmp/out" 2>"$tmp/error"
grep -q 'Provisioning failed' "$tmp/error"
[[ ! -s $tmp/out && $(tail -1 "$HOME/start") == fallback ]]
first_call=$(jq -cn --arg cwd "$root" '{cwd:$cwd,session_id:"first",turn_id:"t1",tool_name:"mcp__demarkus_memory__mark_lookup",tool_input:{query:"project"}}')
for surface in memory knowledge; do
  event=RecallFirst
  [[ $surface == memory ]] || event=ConsultFirst
  jq -e --arg command "bash \"\${PLUGIN_ROOT}/scripts/codex.sh\" $surface $event || exit 0" \
    'any(.hooks.PreToolUse[].hooks[]; .command==$command and .timeout>=10)' "$HOME/$surface/hooks/hooks.json" >/dev/null
  : > "$HOME/start"
  if [[ $surface == knowledge ]]; then
    PLUGIN_ROOT="$HOME/$surface" bash "$HOME/$surface/scripts/codex.sh" "$surface" "$event" <<<'{}'
    [[ ! -s $HOME/start ]]
    echo 'Jira: mcp__jira__.*' > "$state/plugin-knowledge.consult-first"
  fi
  PLUGIN_ROOT="$HOME/$surface" bash "$HOME/$surface/scripts/codex.sh" "$surface" "$event" <<<"$first_call" >"$tmp/out"
  [[ ! -s $tmp/out ]]
  grep -Fxq "codex $surface $event" "$HOME/start"
done
: > "$HOME/start"
printf '%s\tgone\n' "$root" > "$state/project-souls"
codex_hook SessionStart '{}' 2>"$tmp/memory" | jq -e '.hookSpecificOutput.additionalContext |
  contains("$demarkus-memory:soul-join or rebind with $demarkus-memory:soul-default") and
  (split("\n\n# ")[0] | contains("$demarkus-memory:soul-status"))' >/dev/null
PLUGIN_ROOT="$HOME/knowledge"
codex_hook SessionStart '{}' 2>"$tmp/knowledge" | jq -e '[.systemMessage,.hookSpecificOutput.additionalContext] |
  all(contains("$demarkus-knowledge:knowledge-join <broker-url>"))' >/dev/null
grep -q 'Provisioning failed' "$tmp/memory"
if grep -q 'Provisioning failed' "$tmp/knowledge"; then exit 1; fi
grep -Fxq 'hook codex memory SessionStart' "$HOME/start"
grep -Fxq 'hook codex knowledge SessionStart' "$HOME/start"
echo team > "$state/knowledge-systems"
printf 'team\thttps://team.example.org/\n' > "$state/knowledge-urls"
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
record_item '{"type":"ImageGeneration","result":"image data"}'
record_item '{"type":"CommandExecution","command":["rg","-c","curl"],"exit_code":0}'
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
cat > "$tmp/release/codex" <<'STUB'
#!/usr/bin/env bash
set -eu
[[ $* == "mcp list --json" ]]
jq -cn --arg bin "$HOME/.demarkus/bin/demarkus-plugin" '[{name:"work",enabled:true,transport:{type:"stdio",command:$bin,args:["mcp-serve","--memory","work"]}}]'
STUB
export PATH="$tmp/release:$PATH"
offline_start() {
  local fields
  fields=$(jq -cn --arg session "$1" --arg source "$2" '{session_id:$session,source:$source}')
  codex_hook SessionStart "$fields" >/dev/null 2>"$tmp/startup" || { cat "$tmp/startup" >&2; return 1; }
  grep -q 'Provisioning failed' "$tmp/startup" || { cat "$tmp/startup" >&2; return 1; }
}

printf 'work\tmark://old.example.org\t0\t-\n' > "$state/souls"
printf '%s\twork\n' "$root" > "$state/project-souls"
remote=$(jq -c '.tool_name="mcp__work__mark_publish" | .session_id="remote"' <<< "$tagged")
offline_start remote startup
expect_silence PreToolUse "$remote"
printf 'work\tmark://new.example.org\t0\t-\n' > "$state/souls"
offline_start remote compact
codex_hook PreToolUse "$remote" | jq -e '.hookSpecificOutput | .permissionDecision=="deny" and (.permissionDecisionReason|contains("new Codex session"))' >/dev/null
offline_start remote clear
codex_hook PreToolUse "$remote" | jq -e '.hookSpecificOutput.permissionDecision=="deny"' >/dev/null
cleared=$(jq -c '.session_id="cleared"' <<< "$remote")
offline_start cleared compact
codex_hook PreToolUse "$cleared" | jq -e '.hookSpecificOutput.permissionDecision=="deny"' >/dev/null
offline_start cleared clear
expect_silence PreToolUse "$cleared"

pick_stub() {
  [[ $2 == missing ]] && return
  cat > "$1" <<STUB
#!/usr/bin/env bash
if [[ \$1 == codex && \$2 == supported ]]; then
  case $2 in bare) [[ \$# == 2 ]] ;; percall) true ;; *) false ;; esac
  exit
fi
echo "\${0##*/}" >> "\$HOME/ran"
STUB
  chmod +x "$1"
}
pick() {
  local home="$tmp/pick-$1-$2"
  mkdir -p "$home/.demarkus/bin"
  pick_stub "$home/.demarkus/bin/demarkus-plugin" "$1"
  pick_stub "$home/.demarkus/bin/demarkus-plugin-codex" "$2"
  HOME="$home" bash "$root/plugins/codex-memory/scripts/codex.sh" memory PreToolUse </dev/null >/dev/null 2>&1 || true
  ran=$(cat "$home/ran" 2>/dev/null || true)
  [[ $ran == "$3" ]] || { echo "FAIL helper choice: shared $1, -codex $2 ran '$ran', want '$3'" >&2; exit 1; }
}
pick missing bare demarkus-plugin-codex
pick precodex bare demarkus-plugin-codex
pick bare bare demarkus-plugin
pick bare percall demarkus-plugin-codex
pick percall bare demarkus-plugin
pick percall percall demarkus-plugin
pick bare missing demarkus-plugin
echo "PASS Codex memory and knowledge hooks"

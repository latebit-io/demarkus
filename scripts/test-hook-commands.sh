#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
(
  cd "$root"
  jq empty .{claude,cursor}-plugin/marketplace.json \
    plugins/claude-code{,-knowledge}/.claude-plugin/plugin.json plugins/claude-code/.mcp.json \
    plugins/cursor-{memory,knowledge}/{.cursor-plugin/plugin,hooks/hooks}.json plugins/cursor-memory/mcp.json \
    plugins/antigravity-{memory,knowledge}/{plugin,hooks}.json plugins/antigravity-memory/mcp_config.json
  jq -e --slurpfile plugin plugins/antigravity-memory/plugin.json --slurpfile mcp plugins/antigravity-memory/mcp_config.json '
    ($mcp[0].mcpServers | keys[]) as $server |
    .[] | "mcp_\($plugin[0].name)_\($server)_\(.name)" |
    if length > 64 then error("Antigravity cannot load " + .) else . end
  ' client/cmd/demarkus-mcp/testdata/tools-host-lean.json >/dev/null
)
go -C "$root/tools" build -o bin/hook-plugin ./demarkus-plugin
export TMPDIR="$tmp"
unset DEMARKUS_TAINT_STRICTNESS DEMARKUS_KNOWLEDGE_STRICTNESS DEMARKUS_RECALL_FIRST DEMARKUS_CONSULT_FIRST
unset DEMARKUS_MEMORY_CONSENT DEMARKUS_KNOWLEDGE_CONSENT
fail() { echo "FAIL: $plugin $*" >&2; exit 1; }
run() { (cd "$path" && ./hooks/run.sh "$agent" "$surface" "$1") <<<"$2" ; }
mkfifo "$tmp/input"
run_open() (
  exec 3<>"$tmp/input"
  { sleep "${3:-0}"; printf '%s' "$2" >&3; } &
  writer=$!
  "$path/hooks/run.sh" "$agent" "$surface" "$1" <&3 || exit 1
  wait "$writer"
)
expect_block() {
  local rc=0
  run "$1" "$2" >"$tmp/out" 2>"$tmp/err" || rc=$?
  [[ $rc == 2 && ! -s $tmp/out ]] && grep -q 'call blocked' "$tmp/err" || fail "unchecked $1"
}
expect_cursor_activity() {
  local dir="$TMPDIR/demarkus-memory-cursor-check-1" project="$HOME/work tree" edit stop journal end
  edit='{"hook_event_name":"afterFileEdit","conversation_id":"check-1","edits":[{"conversation_id":"other","hook_event_name":"sessionEnd"}]}'
  mkdir -p "$project"
  git init -q "$project"
  touch "$project/project-only.txt"
  stop=$(jq -cn --arg cwd "$project" '{conversation_id:"check-1",hook_event_name:"stop",status:"completed",$cwd}')
  journal='{"conversation_id":"check-1","hook_event_name":"afterMCPExecution","tool_name":"mark_append","tool_input":{"route":"today"}}'
  end='{"conversation_id":"check-1","hook_event_name":"sessionEnd"}'
  touch "$HOME/.demarkus/plugin-memory.conf"
  run_open activity "$edit" 4.3
  [[ -f "$dir/changed" ]] || fail "delayed edit missing"
  [[ -z $(run activity "${stop/completed/cancelled}") ]] || fail "interrupted stop nudged"
  run activity "$(jq '.tool_input |= tojson' <<<"$journal")"
  [[ -f "$dir/journal-write" && -z $(run activity "$stop") ]] || fail "journal was ignored"
  run activity "$edit"
  run activity "${journal/today/not-today}"
  [[ ! -e "$dir/journal-write" ]] || fail "stale journal"
  run activity "$stop" | jq -e '.followup_message | contains("journal") and contains("project-only.txt")' >/dev/null || fail "missing project reminder"
  [[ -z $(run activity "$stop") ]] || fail "repeated reminder"
  run activity "$end"
  [[ ! -e "$dir" ]] || fail "activity retained"
  mv "$bin" "$bin.paused"
  run activity "$edit"
  [[ -f "$dir/changed" ]] || fail "edit lost without helper"
  [[ -z $(run activity "$journal" 2>"$tmp/err") && ! -f "$dir/journal-write" ]] || fail "unchecked journal"
  [[ -z $(run activity "$stop" 2>"$tmp/err") && ! -e "$dir/nudged" ]] || fail "unchecked nudge"
  mv "$bin.paused" "$bin"
  run activity "$stop" | jq -e '.followup_message | contains("project-only.txt")' >/dev/null || fail "lost reminder after recovery"
  run activity "$journal"
  mv "$bin" "$bin.paused"
  run activity "$edit"
  [[ ! -e "$dir/journal-write" ]] || fail "edit retained a stale journal without helper"
  run activity "$end"
  [[ ! -e "$dir" ]] || fail "activity retained without helper"
  cat >"$bin" <<'REFUSE'
#!/bin/bash
if [[ $1 == hook && $2 == supported ]]; then exit 0; fi
if jq -e '.hook_event_name == "sessionEnd"' >/dev/null; then
  dir="$TMPDIR/demarkus-memory-cursor-check-1"
  mkdir -m 700 "$dir" && touch "$dir/changed" || exit 9
fi
exit 7
REFUSE
  chmod +x "$bin"
  run activity "$edit" 2>"$tmp/err"
  [[ -s $tmp/err && ! -e $dir ]] || fail "replayed failed edit"
  run activity "$end" 2>"$tmp/err"
  [[ -s $tmp/err && -f $dir/changed ]] || fail "replayed cleanup on replacement state"
  printf '#!/bin/bash\nexit 7\n' >"$bin"
  chmod +x "$bin"
  run activity "$end" 2>"$tmp/err"
  [[ -s $tmp/err && -f $dir/changed ]] || fail "replayed cleanup after failed probe"
  mv "$bin.paused" "$bin"
  run activity "$stop" | jq -e '.followup_message | contains("project-only.txt")' >/dev/null || fail "lost replacement reminder"
  run activity "$end"
  [[ ! -e $dir ]] || fail "cleanup after recovery failed"
  mkdir "$dir"
  echo intact >"$HOME/other"
  ln -s "$HOME/other" "$dir/changed"
  run activity "$edit" 2>"$tmp/err"
  grep -q 'intact' "$HOME/other" && [[ -s $tmp/err ]] || fail "unsafe activity marker"
  rm "$dir/changed"
  rmdir "$dir"
}
expect_consult() {
  local session=$1 call result
  case $agent in
    claude) call='{"session_id":"SESSION","prompt_id":"p","tool_name":"mcp__jira__search","tool_input":{}}' ;;
    cursor) call='{"conversation_id":"SESSION","generation_id":"g","tool_name":"search","mcp_server_name":"jira","tool_input":"{}"}' ;;
    antigravity) call='{"conversationId":"SESSION","lastUserInput":"find","toolCall":{"name":"call_mcp_tool","args":{"ServerName":"jira","ToolName":"search","Arguments":{}}}}' ;;
  esac
  call=${call/SESSION/$session}
  if [[ $agent == claude && $session == legacy ]]; then
    result=$({ printf '%s' "${call%?}"; sleep 2.3; printf '}'; } | "$path/hooks/run.sh" "$agent" "$surface" consult-first)
  else
    result=$(run consult-first "$call")
  fi
  jq -e '(.hookSpecificOutput.permissionDecision // .permission // .decision) == "deny" and
    ((.hookSpecificOutput.permissionDecisionReason // .agent_message // .reason) | startswith("Jira:"))' <<<"$result" >/dev/null ||
    fail "$session missing consult refusal: $result"
  result=$(run consult-first "$call")
  [[ -z $result || ( $agent == antigravity && $result == '{}' ) ]] || fail "second consult refused"
}

checked=0
for plugin in claude-code claude-code-knowledge {cursor,antigravity}-{memory,knowledge}; do
  case $plugin in
    claude-code*) agent=claude manifest=.claude-plugin/plugin.json ;;
    cursor-*) agent=cursor manifest=hooks/hooks.json ;;
    antigravity-*) agent=antigravity manifest=hooks.json ;;
  esac
  case $plugin in
    *-knowledge) surface=knowledge first=consult-first ;;
    *) surface=memory first=recall-first ;;
  esac
  path="$tmp/plugin root/$plugin"
  export HOME="$tmp/$plugin" CLAUDE_PLUGIN_ROOT="$path"
  bin="$HOME/.demarkus/bin/demarkus-plugin"
  mkdir -p "$(dirname "$bin")" "$(dirname "$path")"
  cp -R "$root/plugins/$plugin" "$path"
  printf '#!/usr/bin/env bash\necho bootstrap >> "$HOME/starts"\nexit 1\n' > "$path/scripts/bootstrap.sh"
  ln -s "$root/tools/bin/hook-plugin" "$bin"
  jq -er '.hooks // .[] | .. | objects | select(.command?) | [.command,.timeout] | @tsv' "$path/$manifest" >"$tmp/commands"
  grep -Fq "/hooks/run.sh $agent $surface $first" "$tmp/commands" || fail "missing $first"
  if [[ $surface == knowledge ]]; then
    mkdir "$HOME/probe"
    printf '#!/bin/sh\ntouch "$HOME/probe/started"\nexit 1\n' > "$HOME/probe/helper"
    chmod +x "$HOME/probe/helper"
    mv "$bin" "$HOME/probe/real"
    ln -s "$HOME/probe/helper" "$bin"
    run consult-first '{}' >/dev/null
    [[ ! -f $HOME/probe/started ]] || fail "unconfigured consult started a process"
    mv -f "$HOME/probe/real" "$bin"
    echo knowledge >"$HOME/.demarkus/knowledge-systems"
    echo 'Jira: mcp__jira__.*' >"$HOME/.demarkus/plugin-knowledge.consult-first"
    expect_consult current
  fi
  secret='-----BEGIN RSA PRIVATE KEY-----'
  payload=$(jq -cn --arg body "$secret" '{session_id:"s",conversation_id:"c",prompt_id:"p",tool_name:"mcp__demarkus-memory__mark_append",tool_input:{url:"/x",body:$body}}')
  if [[ $agent == antigravity ]]; then
    payload=$(jq -c '{conversationId:"ag",toolCall:{name:"call_mcp_tool",args:{ServerName:"demarkus-memory",ToolName:"mark_append",Arguments:.tool_input}}}' <<<"$payload")
  fi
  while IFS=$'\t' read -r command timeout; do
    case $agent:$command in
      claude:'"${CLAUDE_PLUGIN_ROOT}"/hooks/'*|cursor:'./hooks/'*|antigravity:'bash ./hooks/'*) ;;
      *) fail "invalid hook path: $command" ;;
    esac
    [[ $command == *"/hooks/run.sh $agent $surface "* ]] || fail "wrong adapter: $command"
    if [[ $command == *-first ]]; then ((timeout >= 10)) || fail "short first check"; fi
    if [[ $command == *gate-pre ]]; then
      bound=$(sed -n 's/^write_timeout=//p' "$path/hooks/run.sh")
      grace=$(sed -n 's/^grace=//p' "$path/hooks/run.sh")
      ((bound >= 20 && grace > 2 && bound + grace + 2 < timeout)) || fail "short write check"
    fi
    (cd "$path" && bash -c "$command") <<<"$payload" >"$tmp/out" 2>"$tmp/err" || fail "$command: $(cat "$tmp/err")"
    if grep -Eqi 'unsupported|no such file|command not found|usage: demarkus-plugin' "$tmp/err"; then fail "$(cat "$tmp/err")"; fi
    if [[ $command == *gate-pre ]]; then
      jq -e '(.hookSpecificOutput.permissionDecision // .permission // .decision) == "deny"' "$tmp/out" >/dev/null || fail "unsafe write passed $command"
    fi
    if [[ $command == *session-start && $plugin != claude-code ]]; then
      grep -q 'bootstrap failed' "$tmp/err" || fail "unreported startup failure"
    fi
    if [[ $agent == antigravity ]]; then
      jq -e 'type=="object"' "$tmp/out" >/dev/null || fail "missing JSON: $command"
    fi
    checked=$((checked+1))
  done <"$tmp/commands"
  [[ $plugin != claude-code || ! -f $HOME/starts ]] || fail "sandbox downloaded helper"

  if [[ $agent == antigravity ]]; then
    encoded=$(jq -c '.toolCall.args |= tojson' <<<"$payload")
    run gate-pre "$encoded" | jq -e '.decision=="deny"' >/dev/null || fail "encoded write bypassed gate"
    ask=$(jq -c '.toolCall.args.Arguments={url:"/x",body:"hi",metadata:{retention:1}}' <<<"$payload")
    run gate-pre "$ask" | jq -e '.decision=="force_ask"' >/dev/null || fail "no native ask"
    if [[ $surface == memory ]]; then
      run_open gate-pre "$ask" |
        jq -e '.decision=="force_ask"' >/dev/null || fail "open input lost the approval"
      { sleep 2.3; printf '%s' "$ask"; } |
        "$path/hooks/run.sh" "$agent" "$surface" gate-pre |
        jq -e '.decision=="force_ask"' >/dev/null || fail "late input changed the write decision"
    fi
    [[ $(run gate-pre '{"toolCall":{"name":"edit_file"}}') == '{}' ]] || fail "non-write intercepted"
  else
    expect_block gate-pre 'null'
  fi
  if [[ $plugin == cursor-memory ]]; then expect_cursor_activity; fi
  [[ -z $(run "$first" '{}' 2>"$tmp/err") || $agent == antigravity ]] || fail "advisory error blocked first call"
  rm "$bin"
  if [[ $agent != cursor ]]; then
    PATH=/usr/bin:/bin run session-start '{}' > "$tmp/fallback" 2>"$tmp/err"
    if [[ $agent == antigravity ]]; then
      jq -er '.injectSteps[0].systemMessage.systemMessage' "$tmp/fallback" > "$tmp/context"
    else
      cp "$tmp/fallback" "$tmp/context"
    fi
    awk '!body && (/^<!--.*-->$/ || /^$/) {next} {body=1;print}' "$path/context/session-guidance.md" | diff - "$tmp/context" || fail "static fallback"
  fi
  echo '{"plugin_name":"example","consent_mode":"opt-in","surface":"'"$surface"'"}' > "$path/context/brand.json"
  if [[ $agent == antigravity ]]; then
    PATH=/usr/bin:/bin run session-start '{}' >"$tmp/fallback" 2>"$tmp/err"
    jq -es --arg surface "$surface" 'length == 1 and (.[0].injectSteps[0].systemMessage.systemMessage |
      contains("off this session") and (contains("mark_lookup") == ($surface == "knowledge")))' "$tmp/fallback" >/dev/null ||
      fail "invalid opt-in fallback"
  fi
  if [[ $agent == antigravity && $surface == memory ]]; then
    ln -s "$root/tools/bin/hook-plugin" "$bin"
    for tool in mark_fetch mark_append; do
      call=$(jq -c --arg tool "$tool" '.toolCall.args |= (.ServerName="example" | .ToolName=$tool)' <<<"$payload")
      run consent-pre "$call" | jq -e --arg tool "$tool" '.decision=="deny" and (.reason|contains($tool))' >/dev/null || fail "missing consent for $tool"
    done
    rm "$bin"
  fi
  for mode in missing disabled crash; do
    if [[ $mode == disabled ]]; then
      touch "$bin"
      chmod 600 "$bin"
    elif [[ $mode == crash ]]; then
      printf '#!/usr/bin/env bash\nexit 7\n' > "$bin"
      chmod +x "$bin"
    fi
    case $agent in
      antigravity)
        verdict=$(run gate-pre "$payload" 2>"$tmp/err")
        if [[ $mode != missing ]]; then
          jq -e '.decision=="deny"' <<< "$verdict" >/dev/null || fail "write survived $mode"
          run gate-pre "$encoded" 2>/dev/null | jq -e '.decision=="deny"' >/dev/null || fail "encoded write survived crash"
          nested=$(jq -c '.toolCall.args.Arguments.ToolName = "other" | .toolCall.args |= (tojson | sub("\"ToolName\":"; "\"ToolName\":\n"))' <<<"$payload")
          run gate-pre "$nested" 2>/dev/null | jq -e '.decision=="deny"' >/dev/null || fail "nested name hid write"
          search='{"toolCall":{"name":"call_mcp_tool","args":{"ToolName":"search","Arguments":{"query":"caf\u00e9","filter":{"name":"mark_publish"}}}}}'
          [[ $(run gate-pre "$search" 2>/dev/null) == '{}' ]] || fail "refused ordinary search"
          [[ $(run gate-pre "$(jq -c '.toolCall.args |= tojson' <<<"$search")" 2>/dev/null) == '{}' ]] || fail "refused encoded search"
          for tool in mark_fetch bookmark_publish watermark_append; do
            call=$(jq --arg name "$tool" '.toolCall.args.ToolName=$name' <<<"$search")
            [[ $(run gate-pre "$call" 2>/dev/null) == '{}' ]] || fail "refused $tool"
            [[ $(run gate-pre "$(jq -c '.toolCall.args |= tojson' <<<"$call")" 2>/dev/null) == '{}' ]] || fail "refused encoded $tool"
          done
          [[ $(run gate-pre '{"toolCall":{"name":"call_mcp_tool","args":{"ToolName":"other"}}}' 2>/dev/null) == '{}' ]] || fail "refused unrelated call"
          run gate-pre '{"toolCall":{"name":"mcp_soul_mark_append"}}' 2>/dev/null |jq -e '.decision=="deny"' >/dev/null || fail "eager write survived crash"
        else
          [[ $verdict == '{}' ]] || fail "missing helper"
        fi ;;
      cursor|claude)
        expect_block consent-pre "$payload"
        if [[ $mode != missing ]]; then
          expect_block gate-pre "$payload"
        elif [[ $agent == cursor ]]; then
          [[ $(run gate-pre "$payload" 2>/dev/null) == '{"permission":"allow"}' ]] || fail "missing helper"
        fi
        if [[ $agent == cursor ]]; then
          [[ $(run consent-prompt '{}' 2>/dev/null) == '{"continue":true}' ]] || fail "prompt blocked"
        else
          PATH=/usr/bin:/bin run session-start '{}' >"$tmp/consent" 2>"$tmp/err"
          grep -q 'off this session' "$tmp/consent" || fail "missing consent warning"
          if [[ $surface == knowledge ]]; then
            grep -q 'mark_lookup' "$tmp/consent" || fail "missing read guidance"
          elif grep -q 'mark_lookup' "$tmp/consent"; then
            fail "memory guidance enabled before consent"
          fi
        fi ;;
    esac
    output=$(run "$first" '{}' 2>"$tmp/err") || fail "advisory check blocked on $mode"
    [[ -z $output || $output == '{}' ]] || fail "first call returned $output"
  done
  cat >"$bin" <<'LEGACY'
#!/bin/bash
if [[ $1 == hook ]]; then exit 1; fi
echo "$*" >>"$HOME/legacy"
case $1 in
  provision) echo preparing; exit 1 ;;
  mcp-serve) cat; exit 0 ;;
  guidance) echo "guidance unavailable" >&2; exit 0 ;;
  gate) if [[ $2 == --format && ${legacy_allow:-} == 1 ]]; then echo '{"decision":"allow"}'; exit 0; fi ;;
esac
[[ $DEMARKUS_BRAND_FILE == "$PLUGIN_ROOT/context/brand.json" ]] || exit 7
payload=$(cat) || exit 7
exec "$GATE_TEST_BINARY" "$@" <<<"$payload"
LEGACY
  export GATE_TEST_BINARY="$root/tools/bin/hook-plugin"
  case $agent in
    cursor)
      run consent-prompt '{}' >"$tmp/consent" 2>"$tmp/err"
      grep -Fxq 'consent --event prompt --format cursor' "$HOME/legacy" || fail "legacy consent reply dropped"
      jq -e '.continue' "$tmp/consent" >/dev/null || fail "legacy prompt blocked"
      if [[ $surface == memory ]]; then
        rm "$path/context/brand.json"
        expect_cursor_activity
      fi ;;
    claude)
      "$path/hooks/run.sh" "$agent" "$surface" recall < <(echo '{"prompt":"hello"}'; sleep 6; echo '{}') >"$tmp/ask" 2>"$tmp/err"
      grep -q AskUserQuestion "$tmp/ask" || fail "legacy consent question missing"
      if grep -Eq 'Terminated|Killed' "$tmp/err"; then fail "legacy input timer reported a crash"; fi
      run consent '{}' >"$tmp/consent" 2>"$tmp/err"
      run consent-stop '{}' >"$tmp/consent" 2>"$tmp/err"
      grep -Fxq 'nudge --event consent --format claude --consent-brand' "$HOME/legacy" || fail "legacy consent missing"
      grep -Fxq 'consent --event settle' "$HOME/legacy" || fail "legacy consent never settled" ;;
    antigravity)
      [[ $(run session-start '{}' 2>"$tmp/err") == '{}' ]] || fail "empty legacy guidance"
      [[ $(legacy_allow=1 run gate-pre "$payload" 2>"$tmp/err") == '{}' ]] || fail "legacy allow overrode Antigravity"
      framed=$(jq '.toolCall.args.Arguments.body = ("}{\\\" café" * 1200) | .toolCall.args |= tojson' <<<"$ask")
      run_open gate-pre "$framed" |
        jq -e '.decision=="force_ask"' >/dev/null || fail "legacy open input lost approval" ;;
  esac
  if [[ $surface == knowledge ]]; then
    expect_consult legacy
  else
    run recall-first '{}' >"$tmp/first" 2>"$tmp/err"
    format=$agent-pre
    if [[ $agent == cursor ]]; then format=cursor; fi
    grep -Fxq "gate --recall-first --format $format" "$HOME/legacy" || fail "legacy recall missing"
    [[ $(run mcp-serve initialize 2>"$tmp/err") == initialize ]] || fail "provision polluted MCP"
    [[ $(tail -2 "$HOME/legacy") == $'provision\nmcp-serve' ]] && grep -q 'provision failed' "$tmp/err" ||
      fail "legacy startup skipped provision"
    run gate-pre "$payload" >"$tmp/verdict" || fail "legacy helper unavailable"
    jq -e '(.hookSpecificOutput.permissionDecision // .permission // .decision) == "deny"' "$tmp/verdict" >/dev/null || fail "legacy gate bypassed"
    allowed=$(jq -c 'walk(if type=="object" and has("body") then .body="ok" else . end)' <<<"$payload")
    run gate-pre "$allowed" >"$tmp/verdict" || fail "legacy helper blocked a safe write"
    if grep -q '"deny"' "$tmp/verdict"; then fail "safe write denied"; fi
    sed -e 's/^write_timeout=.*/write_timeout=1/' -e 's/^grace=.*/grace=1/' "$path/hooks/run.sh" >"$tmp/short"
    cp "$tmp/short" "$path/hooks/run.sh"
    if [[ $agent == antigravity ]]; then
      "$path/hooks/run.sh" "$agent" "$surface" gate-pre < <(echo "$payload"; sleep 2) |
        jq -e '.decision=="deny"' >/dev/null || fail "unclosed input lost the write verdict"
      cat >"$bin" <<'STOPPED'
#!/bin/bash
if [[ $2 == supported ]]; then exit 0; fi
trap '' TERM
kill -STOP "$$"
: >"$HOME/resumed"
echo '{}'
STOPPED
      run gate-pre "$payload" 2>"$tmp/err" | jq -e '.decision=="deny"' >/dev/null || fail "late verdict accepted"
      [[ -f $HOME/resumed ]] || fail "stopped helper never resumed"
    fi
    printf '#!/bin/sh\necho partial\ntrap "" TERM\nexec sleep 30\n' >"$bin"
    if [[ $agent == antigravity ]]; then
      run gate-pre "$payload" 2>"$tmp/err" | jq -e '.decision=="deny"' >/dev/null || fail "hung write"
    else
      expect_block gate-pre "$payload"
    fi
  fi
done
echo "PASS $checked hook commands under spaced roots, write guards, consent and startup fallbacks"

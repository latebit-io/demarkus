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
)
go -C "$root/tools" build -o bin/hook-plugin ./demarkus-plugin
export TMPDIR="$tmp"
unset DEMARKUS_TAINT_STRICTNESS DEMARKUS_KNOWLEDGE_STRICTNESS DEMARKUS_RECALL_FIRST DEMARKUS_CONSULT_FIRST
unset DEMARKUS_MEMORY_CONSENT DEMARKUS_KNOWLEDGE_CONSENT
fail() { echo "FAIL: $plugin $*" >&2; exit 1; }
run() { (cd "$path" && ./hooks/run.sh "$agent" "$surface" "$1") <<<"$2" ; }
expect_block() {
  local rc=0
  run "$1" "$2" >"$tmp/out" 2>"$tmp/err" || rc=$?
  [[ $rc == 2 && ! -s $tmp/out ]] && grep -q 'call blocked' "$tmp/err" || fail "unchecked $1"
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
    ask=$(jq -c '.toolCall.args.Arguments={url:"/x",body:"hi",metadata:{retention:1}}' <<<"$payload")
    run gate-pre "$ask" | jq -e '.decision=="force_ask"' >/dev/null || fail "no native ask"
    if [[ $surface == memory ]]; then
      { sleep 2.3; printf '%s' "$ask"; } |
        "$path/hooks/run.sh" "$agent" "$surface" gate-pre |
        jq -e '.decision=="force_ask"' >/dev/null || fail "late input changed the write decision"
    fi
    [[ $(run gate-pre '{"toolCall":{"name":"edit_file"}}') == '{}' ]] || fail "non-write intercepted"
  else
    expect_block gate-pre 'null'
  fi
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
  if [[ $agent == antigravity && $surface == memory ]]; then
    ln -s "$root/tools/bin/hook-plugin" "$bin"
    for tool in mark_fetch mark_append; do
      call=$(jq -c --arg tool "$tool" '.toolCall.args |= (.ServerName="example" | .ToolName=$tool)' <<<"$payload")
      run consent-pre "$call" | jq -e --arg tool "$tool" '.decision=="deny" and (.reason|contains($tool))' >/dev/null || fail "missing consent for $tool"
    done
    rm "$bin"
  fi
  for mode in missing crash; do
    if [[ $mode == crash ]]; then
      printf '#!/usr/bin/env bash\nexit 7\n' > "$bin"
      chmod +x "$bin"
    fi
    case $agent in
      antigravity)
        verdict=$(run gate-pre "$payload" 2>"$tmp/err")
        if [[ $mode == crash ]]; then
          jq -e '.decision=="deny"' <<< "$verdict" >/dev/null || fail "write survived crash"
          [[ $(run gate-pre '{"toolCall":{"name":"call_mcp_tool","args":{"ToolName":"other"}}}' 2>/dev/null) == '{}' ]] || fail "refused unrelated call"
          run gate-pre '{"toolCall":{"name":"mcp_soul_mark_append"}}' 2>/dev/null |jq -e '.decision=="deny"' >/dev/null || fail "eager write survived crash"
        else
          [[ $verdict == '{}' ]] || fail "missing helper"
        fi ;;
      cursor|claude)
        expect_block consent-pre "$payload"
        if [[ $mode == crash ]]; then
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
  if [[ $surface == memory ]]; then
    cat >"$bin" <<'LEGACY'
#!/bin/bash
if [[ $1 == hook ]]; then exit 1; fi
[[ $1 == gate && $2 == --format && -n $DEMARKUS_BRAND_FILE ]] || exit 7
exec "$GATE_TEST_BINARY" "$@"
LEGACY
    export GATE_TEST_BINARY="$root/tools/bin/hook-plugin"
    run gate-pre "$payload" >"$tmp/verdict" || fail "legacy helper unavailable"
    jq -e '(.hookSpecificOutput.permissionDecision // .permission // .decision) == "deny"' "$tmp/verdict" >/dev/null || fail "legacy gate bypassed"
    allowed=$(jq -c 'walk(if type=="object" and has("body") then .body="ok" else . end)' <<<"$payload")
    run gate-pre "$allowed" >"$tmp/verdict" || fail "legacy helper blocked a safe write"
    if grep -q '"deny"' "$tmp/verdict"; then fail "safe write denied"; fi
    sed -e 's/^write_timeout=.*/write_timeout=1/' -e 's/^grace=.*/grace=1/' "$path/hooks/run.sh" >"$tmp/short"
    cp "$tmp/short" "$path/hooks/run.sh"
    if [[ $agent == antigravity ]]; then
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

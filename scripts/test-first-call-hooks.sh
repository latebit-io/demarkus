#!/usr/bin/env bash
# Tests the recall-first and consult-first hooks' contract with the binary.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

plugin_tree() {
  local tree
  tree=$(mktemp -d "$TMP/tree.XXXXXX")
  mkdir -p "$tree/context"
  cp -R "$ROOT/plugins/$1/hooks" "$tree/hooks"
  echo "$tree"
}

stub_home() {
  local home
  home=$(mktemp -d "$TMP/home.XXXXXX")
  mkdir -p "$home/.demarkus/bin"
  case "$1" in
    answers)
      cat > "$home/.demarkus/bin/demarkus-plugin" <<STUB
#!/usr/bin/env bash
{ echo "args=\$*"; echo "brand=\${DEMARKUS_BRAND_FILE:-}"; echo "stdin=\$(cat)"; } >> "$home/calls"
printf '%s' "\${STUB_ANSWER:-}"
STUB
      ;;
    old-bin) printf '#!/usr/bin/env bash\necho "flag provided but not defined" >&2\nexit 2\n' > "$home/.demarkus/bin/demarkus-plugin" ;;
  esac
  [ "$1" = no-bin ] || chmod +x "$home/.demarkus/bin/demarkus-plugin"
  echo "$home"
}

PAYLOAD='{"session_id":"s1","prompt_id":"p1","tool_name":"mcp__incident_io__list_incidents"}'

run() { printf '%s' "$PAYLOAD" | HOME="$1" "$2"; }

check() {
  local label=$1 hook=$2 flag=$3 format=$4 deny=$5 silent=$6 tree home out status
  tree=$(plugin_tree "$label")
  hook="$tree/hooks/$hook"

  if [ "$flag" = consult-first ]; then
    home=$(stub_home answers)
    out=$(STUB_ANSWER="$deny" run "$home" "$hook") || fail "$label: no list exited $?"
    [ "$out" = "$silent" ] || fail "$label: no list gave: $out"
    [ ! -e "$home/calls" ] || fail "$label: the binary ran with no list"
    echo '{"plugin_name": "acme", "consult_first": [' > "$tree/context/brand.json"
    out=$(STUB_ANSWER="$deny" run "$home" "$hook") || fail "$label: a brand list exited $?"
    [ "$out" = "$deny" ] || fail "$label: a brand list did not reach the binary: $out"
    rm "$tree/context/brand.json"
  fi

  listed() { [ "$flag" != consult-first ] || echo "Jira: mcp__jira__.*" > "$1/.demarkus/plugin-knowledge.consult-first"; }

  home=$(stub_home answers)
  listed "$home"
  out=$(STUB_ANSWER="$deny" run "$home" "$hook") || fail "$label: a refusal exited $?"
  [ "$out" = "$deny" ] || fail "$label: refusal not passed through: $out"
  grep -qxF "args=gate --$flag --format $format" "$home/calls" || fail "$label: args: $(cat "$home/calls")"
  grep -qxF "brand=$tree/hooks/../context/brand.json" "$home/calls" || fail "$label: brand file: $(cat "$home/calls")"
  grep -qxF "stdin=$PAYLOAD" "$home/calls" || fail "$label: stdin: $(cat "$home/calls")"
  out=$(cd "$tree/hooks" && printf '%s' "$PAYLOAD" | STUB_ANSWER="$deny" HOME="$home" bash "${hook##*/}") || fail "$label: run by bare name exited $?"
  [ "$out" = "$deny" ] || fail "$label: run by bare name gave: $out"
  grep -qxF "brand=./../context/brand.json" "$home/calls" || fail "$label: bare name brand file: $(cat "$home/calls")"

  for answer in '' '{"permission":"allow"}' '{"decision":"allow"}' "${CLAUDE_DENY//deny/allow}" '{}'; do
    out=$(STUB_ANSWER="$answer" run "$home" "$hook") || fail "$label: answer '$answer' exited $?"
    [ "$out" = "$silent" ] || fail "$label: answer '$answer' passed through: $out"
  done

  for kind in no-bin old-bin; do
    home=$(stub_home "$kind")
    listed "$home"
    status=0
    out=$(run "$home" "$hook" 2>"$TMP/err") || status=$?
    [ "$status" = 0 ] || fail "$label: $kind exited $status, want 0: the call must pass"
    [ "$out" = "$silent" ] || fail "$label: $kind gave: $out"
  done
  grep -q "call allowed" "$TMP/err" || fail "$label: an old binary's failure is not reported"
}

CLAUDE_DENY='{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"r"}}'
CURSOR_DENY='{"permission":"deny","agent_message":"r","user_message":"r"}'
AGY_DENY='{"decision":"deny","reason":"r"}'

check claude-code recall-pre.sh recall-first claude-pre "$CLAUDE_DENY" ''
check claude-code-knowledge consult-pre.sh consult-first claude-pre "$CLAUDE_DENY" ''
check cursor-memory recall.sh recall-first cursor "$CURSOR_DENY" ''
check cursor-knowledge consult.sh consult-first cursor "$CURSOR_DENY" ''
check antigravity-memory recall-pre.sh recall-first antigravity-pre "$AGY_DENY" '{}'
check antigravity-knowledge consult-pre.sh consult-first antigravity-pre "$AGY_DENY" '{}'

codex() {
  local surface=$1 event=$2 home
  home=$(stub_home answers)
  if [ "$event" = ConsultFirst ]; then
    out=$(HOME="$home" PLUGIN_ROOT="$ROOT/plugins/codex-$surface" bash "$ROOT/plugins/codex-$surface/scripts/codex.sh" "$surface" "$event" <<<"$PAYLOAD") ||
      fail "codex $surface: no list exited $?"
    [ -z "$out" ] && [ ! -e "$home/calls" ] || fail "codex $surface: the helper ran with no list"
    echo "Jira: mcp__jira__.*" > "$home/.demarkus/plugin-knowledge.consult-first"
  fi
  HOME="$home" PLUGIN_ROOT="$ROOT/plugins/codex-$surface" bash "$ROOT/plugins/codex-$surface/scripts/codex.sh" "$surface" "$event" <<<"$PAYLOAD" >/dev/null ||
    fail "codex $surface: $event exited $?"
  grep -qxF "args=codex $surface $event" "$home/calls" || fail "codex $surface: args: $(cat "$home/calls")"
  jq -e --arg c "bash \"\${PLUGIN_ROOT}/scripts/codex.sh\" $surface $event || exit 0" \
    '[.hooks.PreToolUse[].hooks[].command] | index($c) != null' "$ROOT/plugins/codex-$surface/hooks/hooks.json" >/dev/null ||
    fail "codex $surface: hooks.json does not run $event failing open"
}
codex memory RecallFirst
codex knowledge ConsultFirst

timeouts() {
  local file=$1 entries=$2 found
  found=$(jq -r "[$entries | select(.command | test(\"recall|consult|RecallFirst|ConsultFirst\")) | .timeout] | @sh" "$ROOT/plugins/$file")
  [ -n "$found" ] || fail "$file: no first-call hook entry"
  for t in $found; do
    [ "$t" -ge 10 ] 2>/dev/null || fail "$file: first-call hook timeout '$t' is under the 10s the lock and probe need"
  done
}

timeouts claude-code/.claude-plugin/plugin.json '.hooks.PreToolUse[].hooks[]'
timeouts claude-code-knowledge/.claude-plugin/plugin.json '.hooks.PreToolUse[].hooks[]'
timeouts cursor-memory/hooks/hooks.json '.hooks.preToolUse[], .hooks.beforeMCPExecution[]'
timeouts cursor-knowledge/hooks/hooks.json '.hooks.beforeMCPExecution[]'
timeouts antigravity-memory/hooks.json '.[].PreToolUse[].hooks[]'
timeouts antigravity-knowledge/hooks.json '.[].PreToolUse[].hooks[]'
timeouts codex-memory/hooks/hooks.json '.hooks.PreToolUse[].hooks[]'
timeouts codex-knowledge/hooks/hooks.json '.hooks.PreToolUse[].hooks[]'

echo "first-call hooks: ok"

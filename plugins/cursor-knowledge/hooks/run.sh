#!/usr/bin/env bash
set -uo pipefail

agent=$1 surface=$2 event=$3
helper="$HOME/.demarkus/bin/demarkus-plugin"
PLUGIN_ROOT="$(cd "$(dirname "$0")/.." && pwd)" || exit 2
export PLUGIN_ROOT

setup_timeout=300
write_timeout=20
grace=3

signal_group() {
  [[ -n $2 ]] || return 0
  kill -0 -- "-$2" 2>/dev/null || return 0
  kill "-$1" -- "-$2" || echo "[demarkus] kill -$1 of process group $2 failed" >&2
}

terminate_group() {
  signal_group CONT "$1"
  signal_group TERM "$1"
}

cancel_group() {
  trap '' HUP INT TERM
  terminate_group "$2"
  signal_group TERM "$3"
  sleep 0.2
  signal_group KILL "$2"
  signal_group KILL "$3"
  wait
  exit "$1"
}

bounded() {
  local seconds=$1 pid="" timer="" rc=0 timer_rc=0
  shift
  trap 'cancel_group 129 "$pid" "$timer"' HUP
  trap 'cancel_group 130 "$pid" "$timer"' INT
  trap 'cancel_group 143 "$pid" "$timer"' TERM
  set -m
  "$@" <&0 &
  pid=$!
  (
    set +m
    sleep "$seconds" 2>/dev/null || { signal_group KILL "$pid"; exit 125; }
    trap 'exit 124' TERM
    if ((grace > 0)); then
      terminate_group "$pid"
      sleep "$grace" 2>/dev/null || { signal_group KILL "$pid"; exit 125; }
    fi
    signal_group KILL "$pid"
    exit 124
  ) </dev/null >/dev/null &
  timer=$!
  set +m
  wait "$pid" 2>/dev/null || rc=$?
  signal_group TERM "$timer"
  wait "$timer" 2>/dev/null || timer_rc=$?
  signal_group KILL "$timer"
  if [[ $timer_rc == 124 ]]; then
    rc=124
  elif [[ $timer_rc != 0 && $timer_rc != 143 ]]; then
    echo "[demarkus] Timer exited $timer_rc" >&2
    rc=125
  fi
  [[ $rc -le 128 && $timer_rc != 124 ]] || signal_group KILL "$pid"
  trap - HUP INT TERM
  return "$rc"
}

launch_memory() {
  bounded "$setup_timeout" bash "$PLUGIN_ROOT/scripts/bootstrap.sh" </dev/null >&2 ||
    echo "[demarkus] bootstrap failed or timed out. Trying installed memory." >&2
  if [[ $agent == codex && ! -x $helper && -x $helper-codex ]]; then
    helper="$helper-codex"
  fi
  if [[ ! -x $helper ]]; then
    echo "[demarkus] Helper missing. Check the download errors above or run bash \"$PLUGIN_ROOT/scripts/bootstrap.sh\"." >&2
    exit 1
  fi
  if "$helper" hook supported </dev/null >/dev/null 2>&1; then
    exec "$helper" launch "$@"
  fi
  bounded "$setup_timeout" "$helper" provision </dev/null >&2 ||
    echo "[demarkus] provision failed or timed out. Trying installed memory." >&2
  exec "$helper" mcp-serve "$@"
}

opt_in() {
  [[ -f $PLUGIN_ROOT/context/brand.json ]] && grep -Eq '"consent_mode"[[:space:]]*:[[:space:]]*"opt-in"' "$PLUGIN_ROOT/context/brand.json"
}

static_guidance() {
  local text="" body file="$PLUGIN_ROOT/context/session-guidance.md"
  if opt_in; then
    if [[ $surface == memory ]]; then
      text="Memory is off this session. The helper cannot check consent."
    else
      text="Knowledge writes are off this session. The helper cannot check consent."
    fi
  fi
  if [[ -z $text || $surface == knowledge ]]; then
    if body=$(awk '!body && (/^<!--.*-->$/ || /^$/) { next } { body = 1; print }' "$file"); then
      text="${text:+$text$'\n'}$body"
    else
      echo "[demarkus] Could not read $file" >&2
    fi
  fi
  if [[ $agent == claude ]]; then
    printf '%s\n' "$text"
    return
  fi
  text="${text//\\/\\\\}"
  text="${text//\"/\\\"}"
  text="${text//$'\t'/\\t}"
  text="${text//$'\r'/\\r}"
  text="${text//$'\n'/\\n}"
  printf '{"injectSteps":[{"systemMessage":{"systemMessage":"%s"}}]}\n' "$text"
}

needs_bootstrap() {
  case $agent:$surface in
    claude:memory) return 1 ;;
    claude:knowledge) [[ -x $helper ]] || command -v claude >/dev/null ;;
    *) return 0 ;;
  esac
}

if [[ $event == mcp-serve ]]; then
  shift 3
  launch_memory "$@"
fi

if [[ $event == consult-first && ! -s $HOME/.demarkus/plugin-knowledge.consult-first && ! -s $PLUGIN_ROOT/context/brand.json ]]; then
  [[ $agent != antigravity ]] || echo '{}'
  exit 0
fi

if [[ $event == session-start ]] && needs_bootstrap; then
  bash "$PLUGIN_ROOT/scripts/bootstrap.sh" </dev/null >&2 ||
    echo "[demarkus] bootstrap failed. Trying the installed helper." >&2
fi

fallback_fields() {
  LC_ALL=C awk -v agent="$agent" '
    function scan(data, root,   part, n, i, j, path, depth, sep, key, c) {
      gsub(/\\\\/, "\034", data)
      gsub(/\\"/, "\035", data)
      n = split(data, part, /"/)
      for (i = 1; i <= n; i += 2) {
        sep = part[i]
        gsub(/[[:space:]]/, "", sep)
        key = part[i-1] ~ /^(conversation_id|hook_event_name|status|toolCall|args|name|ToolName)$/ ? part[i-1] : "?"
        if (sep == ":" && depth <= 3 && key != "?") field[path[depth] "." key] = part[i+1]
        for (j = 1; j <= length(sep); j++) {
          c = substr(sep, j, 1)
          if ((c == "}" || c == "]") && --depth < 0) invalid = 1
          if (c == "{" || c == "[") {
            if (depth < 3) path[depth+1] = !depth ? root : (sep == ":{" ? path[depth] "." key : "?")
            depth++
          }
        }
      }
      if (invalid || depth || n % 2 == 0) exit 1
    }
    { body = body $0 }
    END {
      scan(body, "")
      if (agent == "antigravity") {
        if (field[".toolCall.name"] != "call_mcp_tool") exit 1
        if (".toolCall.args" in field) {
          args = field[".toolCall.args"]
          gsub(/\\[nrt]/, " ", args)
          gsub(/\035/, "\"", args)
          gsub(/\034/, "\\", args)
          scan(args, ".toolCall.args")
        }
        tool = field[".toolCall.args.ToolName"]
        sub(/^MCP:/, "", tool)
        if (tool !~ /^[a-zA-Z0-9_.:-]+$/ || tool ~ /(^|_)mark_(publish|append|archive|curate|promote|graph_publish)$/) exit 1
        exit
      }
      id = field[".conversation_id"]
      event = field[".hook_event_name"]
      if (event == "stop" && field[".status"] != "completed") exit
      if (id ~ /^[A-Za-z0-9_-]+$/ && length(id) <= 128 && event ~ /^(afterFileEdit|afterMCPExecution|stop|sessionEnd)$/) print id, event
    }'
}

legacy_cursor_activity() {
  local fields id action dir marker verdict rc=0
  fields=$(fallback_fields <<<"$1") || return 1
  [[ -n $fields ]] || return 0
  read -r id action <<<"$fields"
  if [[ $action == afterMCPExecution ]]; then
    if [[ ! -x $helper ]]; then
      echo "[demarkus] Helper missing. Cannot check the journal write." >&2
      return 0
    fi
    "$helper" journal-write <<<"$1" || rc=$?
    [[ $rc != 1 ]] || return 0
    [[ $rc == 0 ]] || return 1
  fi
  dir="${TMPDIR:-/tmp}/demarkus-memory-cursor-$id"
  [[ $dir == /* && ! -L $dir ]] || return 1
  umask 077
  if [[ ! -d $dir ]]; then
    [[ $action == after* ]] || return 0
    mkdir "$dir" || [[ -d $dir ]] || return 1
  fi
  [[ -O $dir ]] && cd -P "$dir" && [[ -O . && . -ef $dir && ! -L $dir ]] && chmod 700 . || return 1
  for marker in changed journal-write nudged; do
    [[ ! -L $marker && ( ! -e $marker || -f $marker && -O $marker && ! -s $marker ) ]] || return 1
  done
  set -C
  case $action in
    afterFileEdit)
      [[ -f changed ]] || : > changed || return 1
      rm -f journal-write ;;
    afterMCPExecution) [[ -f journal-write ]] || : > journal-write ;;
    sessionEnd) rm -f changed journal-write nudged && rmdir "$dir" ;;
    stop)
      [[ -x $helper && -f changed && ! -f journal-write && ! -f nudged ]] || return 0
      verdict=$(cd "$OLDPWD" && "$helper" nudge --event session-end --changed-files --format cursor <<<"$1") || return 1
      [[ -n $verdict && ! -e journal-write && ! -e nudged ]] || return 0
      : > nudged && printf '%s\n' "$verdict" ;;
  esac
}

cursor_activity() {
  local payload verdict rc=0 grace=0
  payload=$(bounded 9 hook_payload) || return 1
  if [[ -x $helper ]]; then
    "$helper" hook supported </dev/null >/dev/null 2>&1 || rc=$?
    if [[ $rc == 0 ]]; then
      verdict=$("$helper" hook cursor memory activity <<<"$payload") || return $?
      [[ -z $verdict ]] || printf '%s\n' "$verdict"
      return
    fi
    [[ $rc == 1 ]] || return "$rc"
  elif ! helper_missing; then
    return 126
  fi
  export DEMARKUS_BRAND_FILE="$PLUGIN_ROOT/context/brand.json"
  legacy_cursor_activity "$payload"
}

legacy_hook() {
  local format="$agent-pre" payload verdict rc=0 grace=0
  [[ $agent != cursor ]] || format=cursor
  export DEMARKUS_BRAND_FILE="$PLUGIN_ROOT/context/brand.json"
  case $event in
    gate-pre|consent-pre) exec "$helper" "${event%-pre}" --format "$format" ;;
    gate-post) set -- gate --format "$agent-post" ;;
    recall-first|consult-first) set -- gate "--$event" --format "$format" ;;
    consent-prompt) set -- consent --event prompt --format cursor ;;
    consent) set -- nudge --event consent --format claude --consent-brand ;;
    consent-stop) exec "$helper" consent --event settle </dev/null ;;
    recall|promote|session-end)
      set -- nudge --event "$event" --surface "$surface" --format "$agent"
      if opt_in; then set -- "$@" --consent-brand; fi ;;
    session-start)
      set -- guidance --surface "$surface" --guidance-file "$PLUGIN_ROOT/context/session-guidance.md" --format "$agent"
      if opt_in; then set -- "$@" --consent-brand
      elif [[ $agent != antigravity ]]; then exec "$helper" "$@" </dev/null; fi ;;
    *) echo "[demarkus] $event requires an updated helper." >&2; return 1 ;;
  esac
  payload=$(bounded 4 cat) || rc=$?
  [[ $rc == 0 || $rc == 124 && $payload =~ \}[[:space:]]*$ ]] || return 1
  verdict=$("$helper" "$@" <<<"$payload") || return 1
  if [[ -n $verdict ]]; then printf '%s\n' "$verdict"
  elif [[ $agent == antigravity ]]; then echo '{}'; fi
}

hook_command() {
  local rc=0
  "$helper" hook supported </dev/null >/dev/null 2>&1 || rc=$?
  if [[ $rc == 0 ]]; then exec "$helper" hook "$@"; fi
  [[ $rc == 1 ]] || return 2
  legacy_hook
}

check_write() {
  local verdict
  verdict=$(bounded "$write_timeout" hook_command "$@") || return 2
  if [[ $agent == antigravity ]]; then
    [[ -n $verdict ]] || return 2
    [[ $verdict != '{"decision":"allow"}' ]] || verdict='{}'
  fi
  [[ -z $verdict ]] || printf '%s\n' "$verdict"
}

hook_payload() {
  local LC_ALL=C chunk input="" depth=0 quoted=0 i opens parts
  if [[ $agent == antigravity && $("$helper" hook supported payload </dev/null 2>/dev/null) == payload ]]; then
    exec "$helper" hook payload
  fi
  while IFS= read -r -d '}' chunk; do
    input+="$chunk}"
    chunk=${chunk//\\\\/}
    chunk=${chunk//\\\"/}
    IFS='"' read -r -a parts <<<"${chunk//$'\n'/ } "
    for ((i=quoted; i<${#parts[@]}; i+=2)); do
      opens=${parts[i]//[^\{]/}
      depth=$((depth + ${#opens}))
    done
    quoted=$(((quoted + ${#parts[@]} - 1) % 2))
    if (( !quoted && --depth == 0 )); then
      printf '%s' "$input"
      return
    fi
  done
  return 1
}

helper_missing() {
  local dir
  for dir in "$HOME" "$HOME/.demarkus" "${helper%/*}"; do
    [[ -d $dir && -x $dir ]] && continue
    [[ ! -e $dir && ! -L $dir ]]
    return
  done
  [[ ! -e $helper && ! -L $helper ]]
}

if [[ $agent:$surface:$event == cursor:memory:activity ]]; then
  cursor_activity || echo "[demarkus] Cursor activity failed (exit $?)." >&2
  exit 0
fi

if [[ -x $helper ]] || { [[ $event == gate-pre ]] && ! helper_missing; }; then
  if [[ $agent:$event == antigravity:gate-pre ]]; then
    deadline=$((SECONDS + write_timeout))
    if ! payload=$(bounded "$write_timeout" hook_payload) || [[ -z $payload ]]; then
      echo '{"decision":"deny","reason":"Demarkus could not read the tool call."}'
      exit 0
    fi
    write_timeout=$((deadline - SECONDS))
    ((write_timeout > 0)) || write_timeout=1
    check_write "$@" <<<"$payload" && exit 0
    echo "[demarkus] Write check failed or timed out." >&2
    if fallback_fields <<<"$payload"; then
      echo '{}'
    else
      echo '{"decision":"deny","reason":"Demarkus write check failed. Retry or reinstall the helper."}'
    fi
    exit 0
  fi
  case $event in
    gate-pre|consent-pre) check_write "$@" && exit 0 ;;
    *) (hook_command "$@") && exit 0 ;;
  esac
  echo "[demarkus] $agent $event failed (exit $?)." >&2
elif [[ $event == gate-pre ]]; then
  echo "[demarkus] $helper missing. Allowing the write." >&2
  case $agent in
    cursor) echo '{"permission":"allow"}' ;;
    antigravity) echo '{}' ;;
  esac
  exit 0
fi

case $event in
  gate-pre|consent-pre) echo "[demarkus] $event unavailable, call blocked" >&2; exit 2 ;;
  consent-prompt) echo '{"continue":true}' ;;
  session-start) [[ $agent == cursor ]] || static_guidance ;;
  *) if [[ $agent == antigravity ]]; then echo '{}'; fi ;;
esac

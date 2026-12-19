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
    sleep "$seconds"
    trap 'exit 124' TERM
    if ((grace > 0)); then
      terminate_group "$pid"
      sleep "$grace"
    fi
    signal_group KILL "$pid"
    exit 124
  ) </dev/null >/dev/null &
  timer=$!
  set +m
  wait "$pid" 2>/dev/null || rc=$?
  signal_group TERM "$timer"
  wait "$timer" 2>/dev/null || timer_rc=$?
  if [[ $timer_rc == 124 ]]; then
    rc=124
  elif [[ $timer_rc != 0 && $timer_rc != 143 ]]; then
    echo "[demarkus] Timer exited $timer_rc" >&2
  fi
  [[ $rc -le 128 && $timer_rc != 124 ]] || signal_group KILL "$pid"
  trap - HUP INT TERM
  return "$rc"
}

launch_memory() {
  bounded "$setup_timeout" bash "$PLUGIN_ROOT/scripts/bootstrap.sh" </dev/null >&2 ||
    echo "[demarkus] bootstrap failed or timed out. Trying installed memory." >&2
  if [[ $agent == codex && ! -x $helper && -x $helper-codex ]]; then
    exec "$helper-codex" mcp-serve "$@"
  fi
  if [[ ! -x $helper ]]; then
    echo "[demarkus] Helper missing. Check the download errors above or run bash \"$PLUGIN_ROOT/scripts/bootstrap.sh\"." >&2
    exit 1
  fi
  if "$helper" hook supported </dev/null >/dev/null 2>&1; then
    exec "$helper" launch "$@"
  fi
  if [[ $agent != codex ]]; then
    bounded "$setup_timeout" "$helper" provision </dev/null >&2 ||
      echo "[demarkus] provision failed or timed out. Trying installed memory." >&2
  fi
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
    recall|promote|session-end) set -- nudge --event "$event" --surface "$surface" --format "$agent" --consent-brand ;;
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
  [[ $agent != antigravity || -n $verdict ]] || return 2
  [[ -z $verdict ]] || printf '%s\n' "$verdict"
}

if [[ -x $helper ]]; then
  if [[ $agent:$event == antigravity:gate-pre ]]; then
    payload=""
    deadline=$((SECONDS + write_timeout))
    IFS= read -r -t "$write_timeout" -d '' payload || [[ $? == 1 && -n $payload ]] || {
      echo '{"decision":"deny","reason":"Demarkus could not read the tool call."}'
      exit 0
    }
    write_timeout=$((deadline - SECONDS))
    ((write_timeout > 0)) || write_timeout=1
    check_write "$@" <<<"$payload" && exit 0
    echo "[demarkus] Write check failed or timed out." >&2
    if grep -Eq '"(ToolName|name)"[[:space:]]*:[[:space:]]*"(mcp_[^"]*_)?mark_(publish|append|archive|curate|promote|graph_publish)"' <<<"${payload//$'\n'/ }"; then
      echo '{"decision":"deny","reason":"Demarkus write check failed. Retry or reinstall the helper."}'
    else
      echo '{}'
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

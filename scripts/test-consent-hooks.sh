#!/usr/bin/env bash
# Test: hooks honour a consent brand's opt-in.
#
# Usage: bash scripts/test-consent-hooks.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

# plugin_tree <plugin> <brand.json or "">: echoes a hook tree.
plugin_tree() {
  local tree
  tree=$(mktemp -d "$TMP/tree.XXXXXX")
  mkdir -p "$tree/context" "$tree/scripts"
  cp -R "$ROOT/plugins/$1/hooks" "$tree/hooks"
  cp "$ROOT/plugins/$1/context/session-guidance.md" "$tree/context/"
  printf '#!/usr/bin/env bash\nexit 0\n' > "$tree/scripts/bootstrap.sh"
  [ -z "$2" ] || printf '%s\n' "$2" > "$tree/context/brand.json"
  echo "$tree"
}

# stub_home <with-bin|old-bin|no-bin>: echoes a HOME; its binary logs calls.
stub_home() {
  local home
  home=$(mktemp -d "$TMP/home.XXXXXX")
  mkdir -p "$home/.demarkus/bin"
  case "$1" in
    with-bin)
      cat > "$home/.demarkus/bin/demarkus-plugin" <<STUB
#!/usr/bin/env bash
{ echo "args=\$*"; echo "brand=\${DEMARKUS_BRAND_FILE:-}"; echo "stdin=\$(cat)"; } >> "$home/calls"
STUB
      ;;
    old-bin) printf '#!/usr/bin/env bash\necho "usage: demarkus-plugin <command>" >&2\nexit 1\n' > "$home/.demarkus/bin/demarkus-plugin" ;;
  esac
  [ "$1" = no-bin ] || chmod +x "$home/.demarkus/bin/demarkus-plugin"
  echo "$home"
}

# guidance_stdin <home>: what the guidance call read on stdin.
guidance_stdin() { grep -A2 "^args=guidance " "$1/calls" | sed -n 's/^stdin=//p'; }

OPT_IN='{"plugin_name": "acme-brain", "consent_mode": "opt-in", "surface": "memory"}'
OPT_IN_KNOWLEDGE='{"plugin_name": "acme-knowledge", "consent_mode": "opt-in", "surface": "knowledge"}'
PAYLOAD='{"session_id":"s1","transcript_path":"/t/s1.jsonl","source":"resume"}'

for plugin in claude-code claude-code-knowledge; do
  brand=$OPT_IN off="Memory is off this session"
  if [ "$plugin" = claude-code-knowledge ]; then
    brand=$OPT_IN_KNOWLEDGE off="Knowledge writes are off this session"
  fi
  tree=$(plugin_tree "$plugin" "$brand")

  # No binary, or an older one: the consent hook blocks.
  for kind in no-bin old-bin; do
    home=$(stub_home "$kind")
    status=0
    echo '{}' | HOME="$home" "$tree/hooks/consent-pre.sh" 2>"$TMP/err" || status=$?
    [ "$status" = 2 ] || fail "$plugin: consent hook, $kind, exited $status, want 2"
    grep -q "call blocked" "$TMP/err" || fail "$plugin: consent hook, $kind: block not reported"
  done

  # It hands the payload and brand file to the binary.
  home=$(stub_home with-bin)
  printf '%s' "$PAYLOAD" | HOME="$home" "$tree/hooks/consent-pre.sh" || fail "$plugin: consent hook failed"
  grep -qxF "args=consent --format claude-pre" "$home/calls" || fail "$plugin: consent args: $(cat "$home/calls")"
  grep -qxF "brand=$tree/hooks/../context/brand.json" "$home/calls" || fail "$plugin: consent brand: $(cat "$home/calls")"
  grep -qxF "stdin=$PAYLOAD" "$home/calls" || fail "$plugin: consent stdin: $(cat "$home/calls")"

  # The dialog-answer hook passes its payload; no binary: silent.
  home=$(stub_home with-bin)
  printf '%s' "$PAYLOAD" | HOME="$home" "$tree/hooks/consent-post.sh" || fail "$plugin: consent-post failed"
  grep -qxF "args=nudge --event consent --format claude --consent-brand" "$home/calls" || fail "$plugin: consent-post args: $(cat "$home/calls")"
  grep -qxF "stdin=$PAYLOAD" "$home/calls" || fail "$plugin: consent-post stdin: $(cat "$home/calls")"
  echo '{}' | HOME="$(stub_home no-bin)" "$tree/hooks/consent-post.sh" || fail "$plugin: consent-post without binary failed"

  # The Stop hook settles queued answers; failures stay silent.
  home=$(stub_home with-bin)
  printf '%s' "$PAYLOAD" | HOME="$home" "$tree/hooks/consent-stop.sh" || fail "$plugin: consent-stop failed"
  grep -qxF "args=consent --event settle" "$home/calls" || fail "$plugin: consent-stop args: $(cat "$home/calls")"
  grep -qxF "brand=$tree/hooks/../context/brand.json" "$home/calls" || fail "$plugin: consent-stop brand: $(cat "$home/calls")"
  echo '{}' | HOME="$(stub_home old-bin)" "$tree/hooks/consent-stop.sh" 2>/dev/null || fail "$plugin: consent-stop with an old binary failed"
  echo '{}' | HOME="$(stub_home no-bin)" "$tree/hooks/consent-stop.sh" || fail "$plugin: consent-stop without binary failed"

  # No binary: a consent brand's session start says off.
  HOME="$(stub_home no-bin)" "$tree/hooks/session-start.sh" </dev/null 2>/dev/null | grep -q "^$off: demarkus-plugin is missing, so consent cannot be checked" ||
    fail "$plugin: missing-binary session start does not say consent is unchecked"

  # Consent session start pipes the payload, passes the flag.
  home=$(stub_home with-bin)
  printf '%s' "$PAYLOAD" | HOME="$home" "$tree/hooks/session-start.sh" >/dev/null 2>&1 || fail "$plugin: session start failed"
  grep -q "^args=guidance .*--consent-brand$" "$home/calls" || fail "$plugin: guidance args: $(cat "$home/calls")"
  [ "$(guidance_stdin "$home")" = "$PAYLOAD" ] || fail "$plugin: guidance stdin: $(cat "$home/calls")"

  # A base plugin's session start reads no payload.
  home=$(stub_home with-bin)
  printf '%s' "$PAYLOAD" | HOME="$home" "$(plugin_tree "$plugin" "")/hooks/session-start.sh" >/dev/null 2>&1 || fail "$plugin: base session start failed"
  grep -q "^args=guidance .*--consent-brand" "$home/calls" && fail "$plugin: base guidance flagged consent"
  [ -z "$(guidance_stdin "$home")" ] || fail "$plugin: base guidance got the payload: $(cat "$home/calls")"

  # The recall nudge points the binary at the brand file.
  home=$(stub_home with-bin)
  echo '{"prompt":"hello"}' | HOME="$home" "$tree/hooks/recall-nudge.sh" >/dev/null 2>&1 || fail "$plugin: recall nudge failed"
  grep -qxF "brand=$tree/hooks/../context/brand.json" "$home/calls" || fail "$plugin: recall nudge brand: $(cat "$home/calls")"
  grep -q "^args=nudge .*--consent-brand$" "$home/calls" || fail "$plugin: recall nudge args: $(cat "$home/calls")"
done

# The journal nudge reads consent too.
home=$(stub_home with-bin)
tree=$(plugin_tree claude-code "$OPT_IN")
echo '{}' | HOME="$home" "$tree/hooks/session-journal-nudge.sh" >/dev/null 2>&1 || fail "journal nudge failed"
grep -qxF "brand=$tree/hooks/../context/brand.json" "$home/calls" || fail "journal nudge brand: $(cat "$home/calls")"

echo "consent hooks: ok"

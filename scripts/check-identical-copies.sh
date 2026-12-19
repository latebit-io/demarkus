#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

case ${1-} in
  ''|--sync|--sync-shell) ;;
  *) echo "Usage: $0 [--sync|--sync-shell]" >&2; exit 2 ;;
esac

fail=0
count=0
copies() {
  local file=$1 source="plugins/$2/$1" target copy
  shift 2
  for target in "$@"; do
    copy="plugins/$target/$file"
    if [[ $mode == --sync || $mode == --sync-shell && $file == *.sh ]]; then
      cp -p "$source" "$copy"
    fi
    if ! cmp -s "$source" "$copy" || [[ -x $source && ! -x $copy ]]; then
      echo "drift: $copy differs from $source" >&2
      fail=1
    fi
    count=$((count+1))
  done
}

mode=${1-}
copies scripts/bootstrap.sh claude-code claude-code-knowledge \
  {antigravity,codex,cursor,opencode,pi}-{memory,knowledge}
copies scripts/codex.sh codex-memory codex-knowledge
copies hooks/run.sh claude-code claude-code-knowledge {cursor,antigravity}-{memory,knowledge} codex-memory
copies src/runtime.ts opencode-memory opencode-knowledge pi-{memory,knowledge}
copies src/sessions.ts opencode-memory opencode-knowledge
copies src/opencode.ts opencode-memory opencode-knowledge
copies src/package.ts opencode-memory opencode-knowledge
copies src/host-ask.ts opencode-memory opencode-knowledge
copies src/plugin.ts pi-memory pi-knowledge
copies src/native.ts pi-memory pi-knowledge

[[ $fail == 0 ]] || exit 1
echo "✓ $count plugin copies identical"

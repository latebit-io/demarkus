#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../../.."
go -C tools run ./plugin-prompts write
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
cp -R plugins/claude-code/. "${work}/"
go -C tools build -o bin/eval-plugin ./demarkus-plugin
mkdir "${work}/eval-bin"
cp tools/bin/eval-plugin "${work}/eval-bin/demarkus-plugin"
manifest="${work}/.claude-plugin/plugin.json"
sed 's|/hooks/run.sh claude memory session-start"|/hooks/session-start.sh"|' "$manifest" > "$manifest.tmp"
mv "$manifest.tmp" "$manifest"
cp -R tools/demarkus-plugin/evals "${work}/evals"
rm -rf "${work}/evals/results"

guidance="$(awk 'BEGIN { ORS = "" }
  !body && (/^<!--.*-->$/ || /^$/) { next }
  { body = 1; gsub(/\\/, "\\\\"); gsub(/"/, "\\\""); gsub(/\t/, "\\t"); print (n++ ? "\\n" : "") $0 }' \
  "${work}/context/session-guidance.md")"
head='Project slug: `cwd`. Project root: `/cwd/`. Bound store: `demarkus-memory`.'
stands='Where it stands: no git facts (eval sandbox).'
for state in known new; do
  case "${state}" in
    known) project='Project: known, newest journal entry `/cwd/journal/2026-10-11.md`.' ;;
    new) project='Project: new, no hub at `/cwd/index.md` yet.' ;;
  esac
  printf '{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"%s"}}\n' \
    "${head} ${project}\\n\\n${stands}\\n\\n${guidance}" >"${work}/hooks/session-start.${state}.json"
done
stand_in='#!/usr/bin/env bash
set -uo pipefail
HOOK_DIR="$(cd "$(dirname "$0")" && pwd)"
[[ "${HOME}" != "@HOME@" ]] || { echo "[eval] HOME is the operator home; not installing" >&2; exit 1; }
mkdir -p "${HOME}/.demarkus/bin" &&
  install -m 0755 "${HOOK_DIR}/../eval-bin/demarkus-plugin" "${HOME}/.demarkus/bin/" ||
  { echo "[eval] demarkus-plugin install failed" >&2; exit 1; }
cat "${HOOK_DIR}/session-start.${EVAL_PROJECT:-known}.json"'
printf '%s\n' "${stand_in//@HOME@/${HOME}}" >"${work}/hooks/session-start.sh"
chmod +x "${work}/hooks/session-start.sh"

mkdir -p tools/demarkus-plugin/evals/results
claude plugin eval --trust-plugin --no-publish --ablation none --judge-model sonnet -j 4 \
  --output-dir "tools/demarkus-plugin/evals/results/$(date +%Y%m%dT%H%M%S)" "$@" "${work}"

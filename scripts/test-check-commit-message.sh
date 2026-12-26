#!/bin/bash
set -euo pipefail

check="$(cd "$(dirname "$0")" && pwd)/check-commit-message.sh"

for message in \
  'feat(client): unify browsing, add queries' \
  'fix: preserve pending tab navigation' \
  'chore(plugins): update managed binary pins' \
  'fix(client): resume pending tabs' \
  'chore: kind update' \
  'fix: typo' \
  'feat(client)!: BREAKING CHANGE: retire aliases'; do
  bash "$check" "$message"
done

for message in \
  '' \
  'fix:' \
  'kind update' \
  'feat: unify browsing and add queries' \
  'fix(client) preserve pending tab navigation' \
  'fix(): preserve pending tab navigation' \
  'fix(client):preserve pending tab navigation state' \
  $'fix: preserve pending\ntab navigation' \
  $'fix: preserve pending tab navigation\n\nMore details.'; do
  if bash "$check" "$message" 2>/dev/null; then
    printf 'Unexpectedly accepted %q\n' "$message" >&2
    exit 1
  fi
done

while IFS= read -r key; do unset "$key"; done < <(git rev-parse --local-env-vars)
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
cd "$repo"
git init -q -b main
git config user.email test@example.invalid
git config user.name test
tree=$(git mktree </dev/null)
base=$(git commit-tree "$tree" -m 'before the policy')
good=$(git commit-tree "$tree" -p "$base" -m 'feat(client): unify browsing, add queries')
merge=$(git commit-tree "$tree" -p "$base" -p "$good" -m 'Merge topic')
bash "$check" --range "$base..$merge"
bad=$(git commit-tree "$tree" -p "$merge" -m 'fix: preserve pending tab navigation' -m 'Extra body')
tip=$(git commit-tree "$tree" -p "$bad" -m 'fix: preserve pending tab navigation')
if bash "$check" --range "$base..$tip" 2>failure; then
  echo "Accepted an invalid intermediate commit" >&2
  exit 1
fi
grep -Fq "$bad" failure

echo "✓ commit message cases pass"

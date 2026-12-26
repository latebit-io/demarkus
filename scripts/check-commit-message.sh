#!/bin/bash
set -euo pipefail

check_message() {
  local pattern='^[a-z][a-z0-9-]*(\([^()[:space:]]+\))?!?:([[:blank:]]+[^[:space:]]+){1,4}$'
  if [[ ! $1 =~ $pattern ]]; then
    printf '%s: expected at most five words on one line, e.g. "feat(client): unify browsing, add queries"\n' "$2" >&2
    return 1
  fi
}

if [[ $# == 1 ]]; then
  check_message "$1" "Commit message"
elif [[ $# == 2 && $1 == --range ]]; then
  commits=$(git rev-list --no-merges "$2" --)
  for commit in $commits; do
    message=$(git show -s --format=%B "$commit")
    check_message "$message" "$commit"
  done
else
  echo 'Usage: check-commit-message.sh MESSAGE | --range BASE..HEAD' >&2
  exit 2
fi

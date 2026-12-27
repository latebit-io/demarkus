#!/usr/bin/env bash
set -euo pipefail

releases=$(gh api --paginate "repos/${GH_REPO:-latebit-io/demarkus}/releases?per_page=100" \
  --jq '.[] | select(.draft | not) | .tag_name')
for component in "$@"; do
  version=$(grep -E "^$component/v[0-9]+\.[0-9]+\.[0-9]+$" <<<"$releases" \
    | sed "s#^$component/v##" | sort -V | tail -1) || {
    echo "error: no $component release" >&2
    exit 1
  }
  printf '%s=%s\n' "$component" "$version"
done

#!/usr/bin/env bash
set -euo pipefail

releases=$(gh release list --repo "${GH_REPO:-latebit-io/demarkus}" --exclude-drafts --limit 200)
for component in "$@"; do
  version=$(grep -oE "(^|[[:space:]])$component/v[0-9]+\.[0-9]+\.[0-9]+" <<<"$releases" \
    | sed "s#.*$component/v##" | sort -V | tail -1) || {
    echo "error: no $component release" >&2
    exit 1
  }
  printf '%s=%s\n' "$component" "$version"
done

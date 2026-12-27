#!/usr/bin/env bash
set -euo pipefail

version=$1
companion_released=$2

if git rev-parse --quiet --verify "refs/tags/tools/v$version" >/dev/null; then
  latest=$(git tag --list 'tools/v*' --sort=-v:refname | sed -n '1s#^tools/v##p')
  published=$(bash "${BASH_SOURCE[0]%/*}/latest-release.sh" tools)
  if [[ $companion_released != true && $published == "tools=$latest" ]]; then
    printf 'version=%s\nshould_release=false\n' "$version"
    exit 0
  fi
  version="${latest%.*}.$((${latest##*.} + 1))"
fi
printf 'version=%s\nshould_release=true\n' "$version"

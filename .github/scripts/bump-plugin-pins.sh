#!/usr/bin/env bash
set -euo pipefail

provision="tools/demarkus-plugin/internal/provision/release/release.go"
stage=$(mktemp -d)
pending=()
applying=""

finish() {
  local file failed=0
  if [[ -n "$applying" ]]; then
    for file in "${pending[@]}"; do
      if ! cp -p "$stage/original/$file" "$file"; then
        echo "error: restore $file from $stage/original/$file" >&2
        failed=1
      fi
      if [[ $file == "$applying" ]]; then break; fi
    done
  fi
  if (( failed == 0 )); then rm -rf "$stage"; fi
}
trap finish EXIT

rewrite() {
  local file=$1
  shift
  if [[ ! -e "$stage/$file" ]]; then
    mkdir -p "$stage/${file%/*}" "$stage/original/${file%/*}"
    cp -p "$file" "$stage/original/$file"
    cp -p "$file" "$stage/$file"
    pending+=("$file")
  fi
  "$@" "$stage/$file" >"$stage/output" || {
    echo "error: could not update $file" >&2
    exit 1
  }
  cat "$stage/output" >"$stage/$file"
}

apply_updates() {
  local file
  for file in "${pending[@]}"; do
    applying=$file
    mv "$stage/$file" "$file" || {
      echo "error: could not replace $file, rolling back" >&2
      exit 1
    }
  done
}

emit() {
  echo "$1=$2"
  if [[ -n "${GITHUB_OUTPUT:-}" ]]; then echo "$1=$2" >>"$GITHUB_OUTPUT"; fi
}

bump_manifest() {
  local file=$1 version
  version=$(jq -esr 'select(length == 1) | .[0].version | select(test("^[0-9]+[.][0-9]+[.][0-9]+$")) |
    split(".") | .[2] = (.[2] | tonumber + 1 | tostring) | join(".")' "$file") || {
    echo "error: missing or invalid version in $file" >&2
    exit 1
  }
  rewrite "$file" jq --arg v "$version" '.version = $v'
  case $file in
    */package.json)
      rewrite "${file%/*}/package-lock.json" jq -es --arg v "$version" --slurpfile pkg "$file" \
        'select(length == 1) | .[0] |
          select(($pkg[0].name | type == "string" and length > 0) and
          .name == $pkg[0].name and .packages[""].name == .name) |
          .version = $v | .packages[""].version = $v' ;;
    */.claude-plugin/plugin.json)
      set_marketplace_version .claude-plugin/marketplace.json "./${file%/.claude-plugin/*}" "$version"
      emit "${2}_version" "$version" ;;
    */.cursor-plugin/plugin.json)
      set_marketplace_version .cursor-plugin/marketplace.json "${file%/.cursor-plugin/*}" "$version" ;;
  esac
}

set_marketplace_version() {
  rewrite "$1" awk -v src="$2" -v v="$3" '
    index($0, "\"source\": \"" src "\"") { inblock = 1; seen++ }
    inblock && /"version":/ {
      updated += sub(/"version": "[^"]*"/, "\"version\": \"" v "\"")
      inblock = 0
    }
    inblock && /^[[:space:]]*}/ { inblock = 0 }
    { print }
    END { if (seen != 1 || updated != 1) exit 42 }
  '
}

bump_surface() {
  local surface=$1 claude="claude-code"
  if [[ $surface == knowledge ]]; then claude="claude-code-knowledge"; fi
  bump_manifest "plugins/$claude/.claude-plugin/plugin.json" "$surface"
  bump_manifest "plugins/cursor-$surface/.cursor-plugin/plugin.json"
  bump_manifest "plugins/antigravity-$surface/plugin.json"
  bump_manifest "plugins/codex-$surface/.codex-plugin/plugin.json"
  bump_manifest "plugins/pi-$surface/package.json"
  bump_manifest "plugins/opencode-$surface/package.json"
}

if (( $# )); then
  if [[ $# != 1 || $1 != --versions-only ]]; then
    echo "Usage: $0 [--versions-only]" >&2
    exit 2
  fi
  bump_surface memory
  bump_surface knowledge
  apply_updates
  applying=""
  exit 0
fi

latest() {
  grep -oE "$1/v[0-9]+\.[0-9]+\.[0-9]+" "$stage/releases" \
    | sed "s#$1/v##" | sort -V | tail -1
}

pin() {
  local value
  value=$(sed -nE "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*\"([^\"]+)\".*/\1/p" "$2")
  [[ "$value" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
    echo "error: missing or invalid $1 in $2" >&2
    exit 1
  }
  printf '%s\n' "$value"
}

set_pin() {
  local file=$1 key=$2 version=$3
  rewrite "$file" sed -E "s/^([[:space:]]*${key}[[:space:]]*=[[:space:]]*)\"[^\"]+\"/\1\"$version\"/"
  [[ "$(pin "$key" "$stage/$file")" == "$version" ]] || {
    echo "error: failed to update $key in $file" >&2
    exit 1
  }
}

gh release list --repo "${GH_REPO:-latebit-io/demarkus}" --limit 200 >"$stage/releases"
new_server=$(latest server) || { echo 'error: no server release' >&2; exit 1; }
new_client=$(latest client) || { echo 'error: no client release' >&2; exit 1; }
new_tools=$(latest tools) || { echo 'error: no tools release' >&2; exit 1; }

cur_server=$(pin ServerVersion "$provision")
cur_client=$(pin ClientVersion "$provision")
bootstrap_pins=()
for b in plugins/*/scripts/bootstrap.sh; do
  version=$(pin TOOLS_VERSION "$b")
  bootstrap_pins+=("$version")
done
cur_tools=$(printf '%s\n' "${bootstrap_pins[@]}" | sort -V | head -1)

emit server "$new_server"
emit client "$new_client"
emit tools "$new_tools"

if [[ "$new_server" == "$cur_server" && "$new_client" == "$cur_client" && "$new_tools" == "$cur_tools" ]]; then
  emit changed false
  echo "pins already current (server=$cur_server client=$cur_client tools=$cur_tools)"
  exit 0
fi

if [[ "$new_server" != "$cur_server" || "$new_client" != "$cur_client" ]]; then
  set_pin "$provision" ServerVersion "$new_server"
  set_pin "$provision" ClientVersion "$new_client"
  set_pin "$provision" fallbackToolsVersion "$new_tools"
fi
bump_surface memory
if [[ "$new_tools" != "$cur_tools" ]]; then
  for b in plugins/*/scripts/bootstrap.sh; do
    set_pin "$b" TOOLS_VERSION "$new_tools"
  done
  bump_surface knowledge
fi

apply_updates
emit changed true
echo "bumped: server $cur_server->$new_server, client $cur_client->$new_client, tools $cur_tools->$new_tools"
applying=""

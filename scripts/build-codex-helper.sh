#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../tools"
go build -o bin/demarkus-plugin-codex ./demarkus-plugin
bin/demarkus-plugin-codex codex supported
dest="$HOME/.demarkus/bin/demarkus-plugin-codex"
mkdir -p "$(dirname "$dest")"
install -m 0755 bin/demarkus-plugin-codex "$dest.new.$$"
mv -f "$dest.new.$$" "$dest"

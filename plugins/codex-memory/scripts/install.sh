#!/usr/bin/env bash
set -euo pipefail

bash "$(dirname "$0")/bootstrap.sh"
"$HOME/.demarkus/bin/demarkus-plugin" provision
exec codex plugin add demarkus-memory@demarkus

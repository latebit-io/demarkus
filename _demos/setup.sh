#!/usr/bin/env bash
# Usage: setup.sh [project]. Builds ~/demarkus-demo/<project>, adds memory hub.
set -euo pipefail
DEMOS=$(cd "$(dirname "$0")" && pwd)
NAME=${1:-payments}
DIR="$HOME/demarkus-demo/$NAME"
KNOWLEDGE_URL=${DEMO_KNOWLEDGE_URL:-https://knowledge.demarkus.io/mcp}

if [ -e "$DIR" ]; then
  echo "setup: $DIR exists; pick another project name" >&2
  exit 1
fi
mkdir -p "$DIR/.claude" "$DEMOS/out"
cp "$DEMOS"/fixture/*.py "$DIR"/
printf '# %s\n\nCharges customers through the bank gateway.\n' "$NAME" > "$DIR/README.md"
cat > "$DIR/.claude/settings.local.json" <<JSON
{
  "permissions": {
    "allow": ["Bash", "Read", "Edit", "Write", "Glob", "Grep", "mcp__demarkus-memory", "mcp__knowledge"]
  },
  "claudeMdExcludes": ["$HOME/.claude/CLAUDE.md"]
}
JSON
echo "$NAME" > "$DEMOS/out/project"

# shellcheck source=env.sh
source "$DEMOS/env.sh"
MEMORY_SERVER="\"demarkus-memory\":{\"command\":\"$MEMORY_PLUGIN/scripts/mcp-launch.sh\",\"args\":[\"mcp-serve\"],\"env\":{\"CLAUDE_PLUGIN_ROOT\":\"$MEMORY_PLUGIN\"}}"
echo "{\"mcpServers\":{$MEMORY_SERVER}}" > "$DEMOS/out/mcp-memory.json"
echo "{\"mcpServers\":{$MEMORY_SERVER,\"knowledge\":{\"type\":\"http\",\"url\":\"$KNOWLEDGE_URL\"}}}" > "$DEMOS/out/mcp-promote.json"

claude -p --allowedTools "mcp__demarkus-memory,mcp__plugin_demarkus-memory_demarkus-memory" -- \
  "Add this project to memory: create its hub with a short first journal entry. $NAME charges customers through the bank gateway. Reply with the paths you wrote." < /dev/null

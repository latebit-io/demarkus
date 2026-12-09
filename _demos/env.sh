# Isolated demo claude; DEMO_KNOWLEDGE=1 adds knowledge.
DEMOS=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PLUGINS="$HOME/.claude/plugins/cache/demarkus"
MEMORY_PLUGIN=$(ls -d "$PLUGINS"/demarkus-memory/*/ | sort -V | tail -1)
MEMORY_PLUGIN=${MEMORY_PLUGIN%/}
KNOWLEDGE_PLUGIN=$(ls -d "$PLUGINS"/demarkus-knowledge/*/ | sort -V | tail -1)
KNOWLEDGE_PLUGIN=${KNOWLEDGE_PLUGIN%/}
export PS1='$ ' PYTHONDONTWRITEBYTECODE=1
if [ -n "${DEMO_KNOWLEDGE:-}" ]; then
  DEMO_ARGS=(--mcp-config "$DEMOS/out/mcp-promote.json"
    --plugin-dir "$MEMORY_PLUGIN" --plugin-dir "$KNOWLEDGE_PLUGIN")
else
  DEMO_ARGS=(--mcp-config "$DEMOS/out/mcp-memory.json" --plugin-dir "$MEMORY_PLUGIN")
fi
claude() {
  command claude --permission-mode default --setting-sources project,local \
    --strict-mcp-config "${DEMO_ARGS[@]}" "$@"
}
cd "$HOME/demarkus-demo/$(cat "$DEMOS/out/project")" || return 1

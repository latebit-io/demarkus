# demarkus-knowledge for Antigravity

Connect the [Antigravity](https://antigravity.google) CLI (`agy`) to an **organizational demarkus knowledge system**: a shared, versioned markdown catalog fronted by a demarkus knowledge gateway over HTTPS. The Antigravity port of the Claude Code [`demarkus-knowledge`](../claude-code-knowledge) plugin: same behavior, mapped onto Antigravity's plugin, hook, and MCP surfaces. It shares `~/.demarkus` state with the Claude Code, Cursor, pi, and OpenCode knowledge plugins, so one join covers every harness on the machine.

This is the broker-fronted, multi-writer counterpart to [`demarkus-memory` for Antigravity](../antigravity-memory), which gives you a personal soul. The two are independent plugins and compose.

## What it does

- **`/knowledge-join <broker-url>`**: validate an org broker (RFC 9728 metadata check), derive a server slug, register it as an HTTP MCP server with `agy mcp add`, and record it so the publish gate covers it. Auth is Antigravity's own MCP OAuth against the broker; no tokens to paste or store locally.
- **`/knowledge`**: list the systems you've joined and show each one's `root` hub index.
- **`/knowledge-doctor`**: read-only hygiene audit of a joined system, per world.
- **`knowledge-promote` skill**: the curation cascade that lands a staged document in the catalog; the demarkus-memory plugin's `/promote` invokes it.
- **`knowledge-drift` skill**: once per substantive session in a repository, reports knowledge system documents its commits have outdated.
- **Standing guidance (`SessionStart`)**: when a system is joined, each conversation is steered to consult the shared catalog first for shared subjects.
- **Consult-first check (`PreToolUse`)**: refuses a listed live source once per prompt until the knowledge system has been read. Off until you list sources in `~/.demarkus/plugin-knowledge.consult-first`: [Consult-first check](../claude-code-knowledge/README.md#consult-first-check). A pattern matches `mcp__<ServerName>__<ToolName>`; a tool Antigravity calls directly as `mcp_<server>_<tool>` is matched at every split of its name, so a pattern for a server `jira` also covers a server named `jira_cloud`, and such a tool with `_mark_` in its name is exempt, or counts as a knowledge read, only when a split names a joined store or promote target. Antigravity sends no turn id, so a turn is the prompt's text: the same prompt sent twice in a conversation counts as one turn.
- **Publish gate (`PreToolUse`)**: checks `tags` on writes to a joined system before the call leaves the session; the server enforces the system's write policy on every write.

## Requirements

`bash`, `curl`, `tar`, `install`, `grep`, `awk`, and `sha256sum` or `shasum` on PATH (the bootstrap uses them). macOS and Linux.

## Install

From a checkout:

```bash
git clone https://github.com/latebit-io/demarkus
agy plugin install "$PWD/demarkus/plugins/antigravity-knowledge"
```

Then join a system:

```text
/knowledge-join https://mcp.broker.your-org.com
```

Restart Antigravity and complete OAuth when prompted. `/knowledge` lists joined systems and orients you on each `root` hub.

### Update

`git pull`, then rerun `agy plugin install` on the same directory.

## Local helper

This plugin runs no local demarkus server. It bootstraps the shared `demarkus-plugin` helper for gates, guidance, and registry behavior, and reads the same registry the other knowledge plugins write under `~/.demarkus/` (`knowledge-systems`: one joined MCP server slug per line).

## Architecture

- `hooks.json` routes Antigravity events through `hooks/run.sh` to `demarkus-plugin`. The [hook tests](../../scripts/test-hook-commands.sh) exercise both plugins.
- `scripts/bootstrap.sh`: installs the pinned `demarkus-plugin` binary; byte-identical across every plugin.
- No bundled `mcp_config.json`: joined systems are remote HTTP servers registered per machine in `~/.gemini/config/mcp_config.json` by `/knowledge-join`.
- `skills/` and `context/`: generated distribution artifacts. Edit the monorepo's `plugins/prompt-source/`, then run `cd tools && go run ./plugin-prompts write`.

### Behavior mapping (Claude Code → Antigravity)

| Claude Code hook | Antigravity |
|---|---|
| `SessionStart` (bootstrap, guidance) | `SessionStart` → `injectSteps` system message |
| `PreToolUse` publish gate (deny, ask) | `PreToolUse` on `call_mcp_tool` → `decision: deny` or `force_ask` (prompts despite Always Allow) |
| gate `warn` (PostToolUse) | `PostToolUse` queues it; the next `PreInvocation` injects it |
| `UserPromptSubmit` recall-nudge | `PreInvocation` at the turn's first model call |
| `PreToolUse` consult-first check (deny once per prompt) | `PreToolUse` on MCP calls → `decision: deny`, once per `lastUserInput`; `{}` on a pass, never `allow` |
| `claude mcp add --transport http` | `agy mcp add <slug> <mcp-url>` |

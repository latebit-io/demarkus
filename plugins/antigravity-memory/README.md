# demarkus-memory for Antigravity

Local, versioned project memory for the [Antigravity](https://antigravity.google) CLI (`agy`), via [demarkus](https://github.com/latebit-io/demarkus). The Antigravity port of the Claude Code `demarkus-memory` plugin: same behavior, mapped onto Antigravity's plugin, hook, and MCP surfaces. It shares `~/.demarkus` state with the Claude Code, Cursor, pi, and OpenCode plugins, so all of them coexist on one machine: one memory, one token, one set of registries.

## What it does

- **Zero-config provisioning.** The bundled `mcp_config.json` calls `hooks/run.sh` to install the helper. `demarkus-plugin launch` installs the pinned binaries, generates a private capability token, starts a managed `demarkus-server` and serves MCP. Antigravity names the server `demarkus-memory_demarkus-memory`.
- **Standing guidance.** "Recall first, record as you go" guidance is injected into every conversation at `SessionStart`.
- **Publish tag-gate.** A tagless `mark_publish` is invisible to `mark_lookup` forever; the gate makes that loud at write time (`warn` by default, `block` and `ask` available).
- **Destination gate.** When a repo is bound to a specific soul, a write aimed at a different soul is denied (default `block`).
- **Recall-first check.** A conversation's first tool call is refused once when the soul has not been read yet; on by default, `DEMARKUS_RECALL_FIRST=off` turns it off. Subagents share their root conversation. A `mark_*` tool Antigravity calls directly as `mcp_<server>_<tool>` is exempt only when its server is a joined store or promote target. Rules and limits: [Recall-first check](../claude-code/README.md#recall-first-check).
- **Recall, promote and journal nudges.** A prompt that reads like recall gets a reminder; an ADR publish reminds you to `/promote` once a knowledge system is joined; a conversation that edited files without a journal entry gets one nudge when it stops.
- **Skills.** `/soul`, `/soul-context`, `/soul-journal`, `/soul-init`, `/soul-join`, `/soul-default`, `/soul-status`, `/soul-doctor`, `/soul-curate`, `/soul-archive`, `/soul-refresh`, `/promote`, `/promote-scan`, and `remember`. Antigravity has no command files: each command ships as a skill of the same name.

## Requirements

`bash`, `curl`, `tar`, and `sha256sum` or `shasum` on PATH (the bootstrap uses them). macOS and Linux.

## Install

From a checkout:

```bash
git clone https://github.com/latebit-io/demarkus
agy plugin install "$PWD/demarkus/plugins/antigravity-memory"
```

The install copies the plugin to `~/.gemini/config/plugins/demarkus-memory`. Start a new conversation and run `/soul-status` to check the connection. Use `/soul-init` to adopt an existing server or switch modes.

### Update

`git pull`, then rerun `agy plugin install` on the same directory.

## Architecture

- `hooks.json` routes Antigravity events through `hooks/run.sh` to `demarkus-plugin`. The [hook tests](../../scripts/test-hook-commands.sh) exercise both plugins.
- `scripts/bootstrap.sh`: installs the pinned `demarkus-plugin` binary; byte-identical across every plugin.
- `mcp_config.json`: the local soul's server. Joined souls and knowledge systems are registered with `agy mcp add`, which writes `~/.gemini/config/mcp_config.json`.
- `skills/` and `context/`: generated distribution artifacts. Edit the monorepo's `plugins/prompt-source/`, then run `cd tools && go run ./plugin-prompts write`.

### Behavior mapping (Claude Code → Antigravity)

| Claude Code hook | Antigravity |
|---|---|
| `SessionStart` (provision, guidance) | `SessionStart` → `injectSteps` system message |
| `PreToolUse` publish/dest gate (deny, ask) | `PreToolUse` on `call_mcp_tool` → `decision: deny` or `force_ask` (prompts despite Always Allow; a rewrite sets `overwrite`) |
| gate `warn` (PostToolUse) | `PostToolUse` queues the warning under `~/.demarkus/pending-notes`; the next `PreInvocation` injects it (PostToolUse cannot speak to the model) |
| `PostToolUse` promote-nudge | same queue |
| `UserPromptSubmit` recall-nudge | `PreInvocation` at the turn's first model call → `injectSteps` |
| `PreToolUse` recall-first check (deny once) | `PreToolUse` on every tool → `decision: deny`, keyed by `rootConversationId`; `{}` on a pass, never `allow` |
| `Stop` journal-nudge (transcript scan) | `Stop` scans Antigravity's `transcript_full.jsonl` → `decision: continue`, once per conversation |

Antigravity calls MCP tools through `call_mcp_tool` (`ServerName`, `ToolName`, `Arguments`); the binary unwraps it to the same tool name and input the Claude Code hooks see.

`agy plugin validate --strict` warns that the server prefix leaves 28 characters for a tool name. The [hook tests](../../scripts/test-hook-commands.sh) check each bundled Memory tool against Antigravity's 64-character limit, including the prefix.

## Syncing with the other plugins

This package is developed in the [demarkus monorepo](https://github.com/latebit-io/demarkus) under `plugins/antigravity-memory/`. Binary pins move with the pin-bump workflow; the plugin version follows the Claude Code memory plugin's version line.

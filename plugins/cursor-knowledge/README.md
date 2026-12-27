# demarkus-knowledge for Cursor

Connect [Cursor](https://cursor.com) to an **organizational demarkus knowledge system**: a shared, versioned markdown catalog fronted by a demarkus knowledge gateway over HTTPS. The Cursor port of the Claude Code [`demarkus-knowledge`](../claude-code-knowledge) plugin: same behavior, mapped onto Cursor's plugin, hook, and MCP surfaces. It shares `~/.demarkus` state with the Claude Code, pi, and OpenCode knowledge plugins, so one join covers every harness on the machine.

This is the broker-fronted, multi-writer counterpart to [`demarkus-memory` for Cursor](../cursor-memory), which gives you a personal soul. The two are independent plugins and compose: install both and the soul is your private scratch space while the knowledge system is the shared, authoritative source of truth. Install only this one to work against your org's catalog without running a local server.

## What it does

- **`/knowledge-join <broker-url>`**: validate an org broker (RFC 9728 metadata check), derive a server slug, register it as an HTTP MCP server in `~/.cursor/mcp.json` (`demarkus-plugin registry mcp --harness cursor add-http`), and record it so the publish gate covers it. Auth is Cursor's own MCP OAuth against the broker; no tokens to paste or store locally.
- **`/knowledge`**: list the systems you've joined and show each one's `root` hub index. The counterpart to `/soul`.
- **`/knowledge-doctor`**: read-only hygiene audit of a joined system, per world (orphans, broken links, dangling references, untagged and policy-noncompliant docs, ADR gaps).
- **`knowledge-promote` skill**: the curation cascade that lands a staged document in the catalog: triage (most content correctly stays personal), distill for a shared audience (stripping personal framing, secrets, PII), route to a **writable** world (via `mark_worlds` and each world's `world.md` descriptor), then `mark_promote` on the broker: `dry_run` checks the draft against the write grant, the world's policy, the style rules and the catalog (dedup by title and tags), a human gate capped by the destination's autonomy ceiling, `apply` publishes with provenance. It is the knowledge-side half of the promote bridge: the demarkus-memory plugin's `/promote` invokes it and applies the back-stamp; this side never writes the memory.
- **`knowledge-drift` skill**: once per substantive session in a repository, reports knowledge system documents its commits have outdated.
- **Standing guidance (`sessionStart`)**: when a system is joined, each conversation is steered to consult the shared catalog first for shared subjects, navigate via the `root` hub and `mark://<world>/<path>` URLs, prefer `mark_lookup` with no `url` (every readable world), and (when a soul also exists) keep the soul and system lanes.
- **Consult-first check (`beforeMCPExecution`)**: refuses a listed live source once per generation until the knowledge system has been read. Off until you list sources in `~/.demarkus/plugin-knowledge.consult-first`: [Consult-first check](../claude-code-knowledge/README.md#consult-first-check). A pattern matches `mcp__<mcp_server_name>__<tool_name>`, built from the hook payload. Not yet run in the Cursor app.
- **Publish gate (`beforeMCPExecution`)**: checks `tags` on writes to a joined system before the call leaves the session; the server enforces the system's write policy (required tag axes, allowed values, required fields, strictness) on every write. It gates **only** registered knowledge systems; the local soul and unrelated demarkus servers are left untouched.

## Requirements

`bash`, `curl`, `tar`, `install`, `grep`, `awk`, and `sha256sum` or `shasum` on PATH (the bootstrap uses them). macOS and Linux.

## Install

From the Cursor marketplace, once listed: open **Customize** in the sidebar, find `demarkus-knowledge`, and install at user scope.

From this repository as a marketplace, added from the plugins panel:

```text
Customize → Add Marketplace → Import from GitHub → https://github.com/latebit-io/demarkus (scope: User) → Import
demarkus-knowledge → Add
```

Enable **Auto Refresh** in the marketplace settings so updates follow the repository. The manifest lives at `.cursor-plugin/marketplace.json`.

Locally, from a checkout:

```bash
git clone https://github.com/latebit-io/demarkus
ln -s "$PWD/demarkus/plugins/cursor-knowledge" ~/.cursor/plugins/local/demarkus-knowledge
```

Restart Cursor, then join a system:

```text
/knowledge-join https://mcp.broker.your-org.com
```

Restart Cursor once more and complete OAuth when prompted under Settings → MCP. `/knowledge` lists joined systems and orients you on each `root` hub.

### Cursor Agent

If your installed helper does not list `cursor-agent` in its usage, run `go -C tools build -o bin/demarkus-plugin ./demarkus-plugin` from the repository root. Use `tools/bin/demarkus-plugin` for the setup command below and leave the installed helper in place.

Cursor Agent loads hooks from `--plugin-dir`. To connect a broker from the CLI, run this once with the installed helper and your organization's broker URL.

```bash
"$HOME/.demarkus/bin/demarkus-plugin" cursor-agent knowledge https://knowledge.example.com
```

The command checks the broker and registers its write checks and MCP endpoint together. It keeps existing entries in `~/.cursor/mcp.json`, which the CLI shares with the IDE. Run the enable and login commands it prints. Cursor handles OAuth.

For the example above, verify the connection with `cursor-agent mcp list-tools knowledge`. Start a session with the plugin's hooks and ask Cursor to list worlds using `mark_worlds`. For a local install, use `cursor-agent --plugin-dir "$HOME/.cursor/plugins/local/demarkus-knowledge"`. To include [Memory](../cursor-memory/README.md#cursor-agent), pass its directory with a second `--plugin-dir`.

### Update

Marketplace installs refresh from the repository (enable **Auto Refresh** in marketplace settings, or click **Refresh**). A local symlink follows `git pull`.

## Local helper

This plugin runs no local demarkus server. It bootstraps the shared `demarkus-plugin` helper for gates, guidance, and registry behavior, and reads the same registry the other knowledge plugins write under `~/.demarkus/`:

- `~/.demarkus/knowledge-systems`: one joined MCP server slug per line.

It owns the `plugin-knowledge.*` namespace and never writes the memory plugin's files; it only checks whether a soul is configured so the soul and system guidance appears when relevant.

## Architecture

- `hooks/hooks.json` routes Cursor events through `hooks/run.sh` to `demarkus-plugin`. The [hook tests](../../scripts/test-hook-commands.sh) exercise both plugins.
- `scripts/bootstrap.sh`: installs the pinned `demarkus-plugin` binary; byte-identical across every plugin.
- No bundled `mcp.json`: joined systems are remote HTTP servers registered per machine in `~/.cursor/mcp.json` by `/knowledge-join` or the Cursor Agent setup command.
- `commands/*.md`, `context/`, and `skills/`: generated distribution artifacts. Edit the monorepo's `plugins/prompt-source/`, then run `cd tools && go run ./plugin-prompts write`.

### Behavior mapping (Claude Code → Cursor)

| Claude Code hook | Cursor |
|---|---|
| `SessionStart` (bootstrap, guidance) | `sessionStart` → `additional_context` |
| `PreToolUse` publish gate (deny, ask) | `beforeMCPExecution` → `permission: deny` or `ask` |
| gate `warn` (PostToolUse) | same hook → `permission: allow` plus `agent_message` |
| `UserPromptSubmit` recall-nudge | not available: `beforeSubmitPrompt` cannot inject context |
| `PreToolUse` consult-first check (deny once per prompt) | `beforeMCPExecution` on every MCP call → `permission: deny`, once per `generation_id`; silent on a pass |
| `claude mcp add --transport http` | `registry mcp --harness cursor add-http` → `~/.cursor/mcp.json` |

Cloud agents run no session or MCP hooks and do not read the user-scope `~/.cursor/mcp.json`, so use the desktop IDE or a local Cursor Agent session. No `rules/` fallback ships: an `alwaysApply` rule would cost context on every request in the IDE to reach agents that cannot see the joined server anyway.

## Admin: publishing conventions

A knowledge system's org-wide policy and per-world template live on its `root` hub under `mark://root/.well-known/demarkus/`. See the Claude Code plugin's [`examples/knowledge-system/`](../claude-code-knowledge/examples/knowledge-system/) for the format an admin publishes; joined agents fetch and follow them; the server enforces the policy on every write.

## Syncing with the other plugins

This package is developed in the [demarkus monorepo](https://github.com/latebit-io/demarkus) under `plugins/cursor-knowledge/`. Binary pins move with the pin-bump workflow; the plugin version follows the Claude Code knowledge plugin's version line.

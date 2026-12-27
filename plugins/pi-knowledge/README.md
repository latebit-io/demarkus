# demarkus-pi-knowledge

Join an organizational [demarkus](https://github.com/latebit-io/demarkus) **knowledge system** from the [Pi](https://pi.dev) coding agent. It runs no local server; the small shared `demarkus-plugin` helper provides gates, guidance, and registry behavior while the MCP adapter owns broker OAuth.

## What it does

- **Join over OAuth.** `/knowledge-join <broker-url>` validates the broker (RFC 9728 metadata), derives a slug, and records it as an HTTP MCP server (`{url, auth: "oauth"}`) in `~/.config/mcp/mcp.json`. Pi's built-in MCP support connects it and runs the OAuth sign-in (with `pi-mcp-adapter` installed, the adapter does); the plugin stores no token.
- **Consult-first guidance.** Names the joined systems and injects "check the shared catalog first, navigate via the `root` hub, record durable shared knowledge there" guidance, once per session. Catalog recall prefers `mark_lookup` with no `url`, one lookup across every readable world; it needs a gateway at 0.107.0 or later.
- **Publish tag-gate.** Enforces `tags` + `importance` on writes to a joined system before the call leaves the session; the server enforces the system's policy (required tag axes, allowed values, required fields, strictness) on every write.
- **Recall nudge.** On recall-shaped prompts about shared/org knowledge, reminds the agent to look in the system first.
- **Slash commands.** `/knowledge`, `/knowledge-join`, `/knowledge-doctor`, plus the `knowledge-promote` cascade skill and the `knowledge-drift` check.

## Requirements

- pi 0.99 or later, whose built-in MCP support provides the HTTP and OAuth transport. On an older pi, install [`pi-mcp-adapter`](https://www.npmjs.com/package/pi-mcp-adapter) first (`pi install npm:pi-mcp-adapter`). Where the adapter is installed, on any version, the plugin leaves the connection to it. A server of the same name in pi's own `mcp.json` overrides the plugin's; when it points somewhere else, the plugin warns and registers nothing under that name.
- Bash, curl, tar, install and either sha256sum or shasum for the first helper download.

## Install

This package lives in the demarkus monorepo under `plugins/pi-knowledge/`. pi's `git:` installer reads a repository's **root** `package.json`, so a monorepo subdirectory can't be git-installed directly; install it from a local checkout instead:

```bash
git clone https://github.com/latebit-io/demarkus
pi install ./demarkus/plugins/pi-knowledge   # add -l for project-local scope
```

If the plugin is published as its own repository, the one-line git form works too:

```bash
pi install git:github.com/latebit-io/demarkus-pi-knowledge
```

Then join a system and connect it:

```bash
/knowledge-join https://mcp.broker.your-org.com
```

The system connects on your next prompt; sign in with `/mcp login <slug>`. With `pi-mcp-adapter`, run `/mcp` to connect (and `/mcp-auth <slug>` if prompted). `/knowledge` lists joined systems and orients you on each `root` hub; `/knowledge-doctor` audits catalog hygiene. Remove with `pi remove ./demarkus/plugins/pi-knowledge`.

If you use both Demarkus packages, update Memory and Knowledge together and restart pi. Mixing old and new adapters can prompt twice for a write.

## Architecture

Knowledge checks the helper on session start and leaves broker sign-in to pi. It runs without a local memory server.

- `scripts/bootstrap.sh` installs the shared helper and verifies its checksum.
- `src/plugin.ts` maps pi events and commands. `src/native.ts` handles built-in MCP registration.
- `src/runtime.ts` sends requests to `demarkus-plugin` for guidance, reminders, write decisions and activity checks. A resumed branch replays structured calls without sending tool results.
- Edit commands, skills and guidance in the monorepo’s `plugins/prompt-source/`. Run `go -C tools run ./plugin-prompts write` to refresh them.

Run `npm run typecheck` and `npm test` in this package to check the adapter.

### Behavior mapping (Claude Code → pi)

| Claude Code hook | pi |
|---|---|
| `SessionStart` (guidance / one-time join hint) | `session_start` loads guidance, `before_agent_start` delivers it once |
| `UserPromptSubmit` recall-nudge | `before_agent_start`, on matching `event.prompt` |
| `PreToolUse` publish gate | `tool_call` returning `{ block, reason }` |
| publish gate `warn` (PostToolUse) | `tool_call` allows + injects a reminder message |
| `claude mcp add --transport http` | `/knowledge-join` records an OAuth MCP endpoint through the helper |

## Syncing changes back to the standalone repo

This package is developed in the [demarkus monorepo](https://github.com/latebit-io/demarkus) under `plugins/pi-knowledge/` and mirrored to its own repo (`latebit-io/demarkus-pi-knowledge`) so it can be `pi install`ed via the `git:` one-liner. The monorepo is the source of truth.

After landing changes to `plugins/pi-knowledge/` in the monorepo, re-publish the standalone repo from a monorepo checkout:

```bash
# from the monorepo root, on the branch that has your committed changes
plugins/setup-pi-repos.sh            # --dry-run to preview
```

This is automated: the `.github/workflows/pi-plugin-mirror.yml` workflow runs on every push to `main` that touches `plugins/pi-knowledge/**` and mirrors it for you (it needs a `PI_MIRROR_TOKEN` repo secret with `contents:write` on the standalone repos). The `plugins/setup-pi-repos.sh` script is the manual fallback / bootstrap.

Either way it runs `git subtree split --prefix=plugins/pi-knowledge` to recompute the subdirectory's history and force-pushes it to the standalone repo's default branch, so the standalone repo always matches the monorepo subtree. It only reads **committed** history, so the change must be merged to `main` first. Users then pick up the change with `pi update git:github.com/latebit-io/demarkus-pi-knowledge`.

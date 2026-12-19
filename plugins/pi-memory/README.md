# demarkus-pi-memory

Local, versioned project memory for the [pi](https://pi.dev) coding agent, via [demarkus](https://github.com/latebit-io/demarkus). The pi port of the Claude Code `demarkus-memory` plugin: same behavior, mapped onto pi's extension API. It shares `~/.demarkus` state with the Claude Code plugin, so the two coexist on one machine: one memory, one token, one set of registries.

## What it does

- **Zero-config provisioning.** On session start it downloads the pinned demarkus binaries, generates a `0600` capability token, spawns a managed local `demarkus-server`, and records the `demarkus-memory` MCP server in `~/.config/mcp/mcp.json`. Pi's built-in MCP support connects it in the same session; with `pi-mcp-adapter` installed, the adapter connects it from that file instead.
- **Standing guidance.** Injects "recall first, record as you go" guidance once per session so the agent self-documents to the soul.
- **Publish tag-gate.** A tagless `mark_publish` is invisible to `mark_lookup` forever; the gate makes that loud at write time (`warn` by default, `block`/`ask` available).
- **Destination gate.** When a repo is bound to a specific soul, a write aimed at a different soul is denied (default `block`) so writes land on the right soul.
- **Recall / journal / promote nudges.** Discreet reminders at the moments they matter.
- **Slash commands.** `/soul`, `/soul-context`, `/soul-journal`, `/soul-init`, `/soul-join`, `/soul-default`, `/soul-status`, `/soul-doctor`, `/soul-curate`, `/soul-archive`, `/soul-refresh`, `/promote`, `/promote-scan`, plus the on-demand `remember` skill.

## Requirements

- pi 0.99 or later, whose built-in MCP support surfaces the demarkus tools. On an older pi, install [`pi-mcp-adapter`](https://www.npmjs.com/package/pi-mcp-adapter) first (`pi install npm:pi-mcp-adapter`). Where the adapter is installed, on any version, the plugin leaves the connection to it. A server of the same name in pi's own `mcp.json` overrides the plugin's; when it points somewhere else, the plugin warns and registers nothing under that name.
- Bash, curl, tar, install and either sha256sum or shasum for the first helper download.

## Install

This package lives in the demarkus monorepo under `plugins/pi-memory/`. pi's `git:` installer reads a repository's **root** `package.json`, so a monorepo subdirectory can't be git-installed directly; install it from a local checkout instead:

```bash
git clone https://github.com/latebit-io/demarkus
pi install ./demarkus/plugins/pi-memory     # add -l for project-local scope
```

If the plugin is published as its own repository, the one-line git form works too:

```bash
pi install git:github.com/latebit-io/demarkus-pi-memory
```

On the next session the memory is provisioned automatically and its tools are available in that session. With `pi-mcp-adapter`, run `/mcp` (or restart pi) once after the first session to connect the newly-registered `demarkus-memory` server. Use `/soul-status` to diagnose, `/soul-init` to reconfigure (adopt an existing server, switch modes). Remove with `pi remove ./demarkus/plugins/pi-memory`.

### Update

If you use both Demarkus packages, update Memory and Knowledge together and restart pi. Mixing old and new adapters can prompt twice for a write.

The command depends on how it was installed:

```bash
# installed from a local checkout
git -C demarkus pull && pi install ./demarkus/plugins/pi-memory

# installed via the git: one-liner
pi update git:github.com/latebit-io/demarkus-pi-memory
```

The standalone repo is mirrored from the monorepo on every push to `main`, so a `git:` update picks up a change once that mirror workflow has run. Restart pi (or run `/mcp`) after an update that changes the MCP wiring.

### Update check

On session start, after provisioning, the extension hands `demarkus-plugin update-check` its own `package.json` version along with this plugin's manifest URL and update command; the binary compares against the manifest on the monorepo's `main` branch and the extension notifies when a newer release exists. Notify-only: nothing installs itself, since pi owns the package lifecycle. The binary throttles to one check per 24h (stamp: `~/.demarkus/.update-check-demarkus-pi-memory`), the call is fire-and-forget so it cannot delay the session, and it stays silent when offline. Turn it off with `DEMARKUS_UPDATE_CHECK=0` or by writing `0` to `~/.demarkus/plugin.update-check`. It reads the monorepo (the source of truth), so a `git:`-installed copy can see the notice a workflow run before the mirror repo carries the new version.

## Architecture

Memory starts the managed server with `demarkus-plugin provision` and registers its MCP connection through `demarkus-plugin registry mcp add`.

- `scripts/bootstrap.sh` installs the shared helper and verifies its checksum.
- `src/plugin.ts` maps pi events and commands. `src/native.ts` handles built-in MCP registration.
- `src/runtime.ts` sends requests to `demarkus-plugin` for guidance, reminders, write decisions and activity checks. A resumed branch replays structured calls without sending tool results.
- Edit commands, skills and guidance in the monorepo’s `plugins/prompt-source/`. Run `go -C tools run ./plugin-prompts write` to refresh them.

Run `npm run typecheck` and `npm test` in this package to check the adapter.

### Behavior mapping (Claude Code → pi)

| Claude Code hook | pi |
|---|---|
| `SessionStart` (guidance) | `session_start` loads guidance, `before_agent_start` delivers it once |
| `UserPromptSubmit` recall-nudge | `before_agent_start`, on matching `event.prompt` |
| `PreToolUse` publish/dest gate | `tool_call` returning `{ block, reason }` |
| publish gate `warn` (PostToolUse) | `tool_call` allows + injects a reminder message |
| `PostToolUse` promote-nudge | `tool_result` after a successful ADR publish |
| `Stop` journal-nudge | `session_shutdown` notify (pi can't force an extra turn) |

An `ask` verdict opens a pi confirm dialog for that call; an approved `mark_publish` after an untrusted read carries `source-trust: tainted`. Without a UI (print and JSON modes) it is a block whose reason tells the agent to confirm with the user first. With both demarkus pi plugins loaded, this one owns the gate, so a write asks once. A write after an untrusted read (web, browser, `curl`, `gh api`) warns by default and is stored without the `source-trust` label, so the doctor's tainted review list misses it; `DEMARKUS_TAINT_STRICTNESS=ask` makes it ask and labels an approved publish, `off` silences it.

## Syncing changes back to the standalone repo

This package is developed in the [demarkus monorepo](https://github.com/latebit-io/demarkus) under `plugins/pi-memory/` and mirrored to its own repo (`latebit-io/demarkus-pi-memory`) so it can be `pi install`ed via the `git:` one-liner. The monorepo is the source of truth.

After landing changes to `plugins/pi-memory/` in the monorepo, re-publish the standalone repo from a monorepo checkout:

```bash
# from the monorepo root, on the branch that has your committed changes
plugins/setup-pi-repos.sh            # --dry-run to preview
```

This is automated: the `.github/workflows/pi-plugin-mirror.yml` workflow runs on every push to `main` that touches `plugins/pi-memory/**` and mirrors it for you (it needs a `PI_MIRROR_TOKEN` repo secret with `contents:write` on the standalone repos). The `plugins/setup-pi-repos.sh` script is the manual fallback / bootstrap.

Either way it runs `git subtree split --prefix=plugins/pi-memory` to recompute the subdirectory's history and force-pushes it to the standalone repo's default branch, so the standalone repo always matches the monorepo subtree. It only reads **committed** history, so the change must be merged to `main` first. Users then pick up the change with `pi update git:github.com/latebit-io/demarkus-pi-memory`.

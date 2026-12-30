# demarkus-memory

Persistent, versioned project memory for Claude Code, served by a local demarkus server: your **soul**, a memory store of your own.

This is the personal counterpart to [`demarkus-knowledge`](../claude-code-knowledge), which connects Claude Code to a shared organizational knowledge system. The two are independent plugins and compose cleanly: draft and think in your soul, promote to the knowledge system when the material is ready for others.

## Install

```text
/plugin marketplace add latebit-io/demarkus
/plugin install demarkus-memory@demarkus
```

Zero-config: the plugin spawns a local `demarkus-server`, generates a capability token, and wires the `mark_*` MCP tools (fetch, list, lookup, publish, append, archive, explore, and more).

Claude Code loads `mark_lookup`, `mark_fetch`, `mark_append` and `mark_publish` at session start, about 1,500 tokens in every session for each store served by the local `demarkus-mcp`. The other tools, and all tools of a soul joined through an HTTPS broker, wait behind tool search.

## What it does

- **`/soul`**: show your soul's index.
- **`/soul-init`**: detect and configure your soul (reuse existing or install new).
- **`/soul-join`**: join a remote soul, store its token in a 0600 file, and bind it to the project.
- **`/soul-default`**: set the project's default demarkus write target.
- **`/soul-context`**: restore session context from the project's soul (recent journal, active work).
- **`/soul-journal`**: append an entry to today's journal.
- **`/soul-status`**: show connection state and verify health.
- **`/soul-doctor`**: read-only hygiene audit (orphans, broken links, untagged docs, stale index entries, hub and document shape, ADR gaps), one `mark_doctor` call over the store.
- **`/soul-curate`**: bring one document into shape (summary, stable headings, hub rules, a split into hub plus topic files when it outgrows one fetch), or apply `/soul-doctor`'s fixable findings across a directory: `mark_curate` reports and proposes, a human gate (skipped when the report header says `approval: none`), `mark_curate` applies.
- **`/soul-archive`**: archive one document or every live document under a directory (history kept, hidden from lists and lookup) and drop the hub bullets that linked it: one `mark_archive` call after a human gate.
- **`/promote`**: lift a soul document to a shared knowledge system: `mark_promote` stages it, the knowledge plugin's skill distills and publishes through `mark_promote` on the destination, `mark_promote` back-stamps.
- **`/promote-scan`**: sweep the soul for promotion candidates (`mark_doctor` with `promotion`).
- **`/soul-refresh`**: refresh promoted documents from the knowledge system, the downward leg of the coherence edge: `mark_promote` compares the soul copy with the live body and republishes it after the gate.
- **`remember` skill**: routing rules for recall and recording (which file gets decisions, lessons, patterns, journal entries).

### Claude Cowork

The same plugin runs in Cowork with local MCP servers enabled. Its MCP server starts on your machine, so the `mark_*` tools reach the soul, but Cowork's shell and hooks run in a sandbox without `~/.demarkus`: the session hook injects the standing guidance without the project header, gates and nudges stay quiet, commands ask which project to use, and `/soul-init`, `/soul-join`, `/soul-default`, `/soul-status`, `/promote`, `/promote-scan` and `/soul-refresh` say to run from a terminal session. The play: install in Claude Code, run `/soul-init` (and any `/soul-join` or `/soul-default`) there once, then work in either; the default local soul alone needs no terminal step, since the launcher provisions it on first start. Replaces the retired `demarkus-cowork`; uninstall it first, since both register the same local MCP server.

## Hooks

- **SessionStart**: standing guidance so sessions consult the soul first and record as they go, with a header naming the project, its soul and where the work stands. It reprovisions only where the plugin config exists; the MCP launcher installs and provisions.
- **Publish tag-gate (Pre/PostToolUse)**: enforces `tags` and sane `importance` on `mark_publish` so documents stay findable via `mark_lookup`.
- **Journal nudge (Stop)**: end-of-session reminder to journal when files changed but nothing was recorded.
- **Recall and promote nudges (UserPromptSubmit)**: reminders to check the soul on recall-shaped questions and to promote ready material.
- **Recall-first check (PreToolUse)**: refuses a session's first tool call once when the soul has not been read yet. See below.

### Recall-first check

Guidance asks the agent to recall before it starts; the check makes the first step notice. On by default.

- **What is refused.** The first tool call of a session, whatever the tool, when no soul read came before it: `mark_lookup`, `mark_fetch` or `mark_explore` on a memory. The refusal names the project root, `/` and the store, and tells the agent to look the task's subject up and retry, or to retry at once when the session has no tool for that store.
- **Once per session.** After that one refusal, or after a soul read, the check is silent for the rest of the session. Subagents share their parent's session. A session costs at most one extra step.
- **Never refused.** Any `mark_*` tool, `ToolSearch` and `Skill`. These do not use up the refusal either.
- **Only where there is something to recall.** The project must be known in its store. A new project, a stale binding, an unconfigured local soul, a store that does not answer within 3 seconds or a soul reached through an HTTPS broker (its sign-in belongs to the host, so the hook cannot look) gets no refusal, and the session is not checked again. For a store that did not answer or sits behind a broker, the hook's stderr says why.
- **Off.** `DEMARKUS_RECALL_FIRST=off`, or `off` in `~/.demarkus/plugin-memory.recall-first`.
- **Fails open.** The call passes when `demarkus-plugin` is missing or older than the check, when the host sends no session id, or when `~/.demarkus/firstcall/` cannot be written. The hook only refuses: when it does not, it prints nothing and grants nothing, so the host's own approval rules decide.

Limits:

- The check sees that a soul read was issued, not that it succeeded or was on the subject.
- A soul read issued in the same step as another call may not count yet: that other call can still be refused, once.
- A session whose first call is also a listed live source of the knowledge plugin's consult-first check gets both refusals on that call.
- It runs before every tool call and exits in a few tens of milliseconds once the session is settled. In a branded plugin whose memory is opt-in and still off, it reads the transcript on every call.
- Each session keeps one small record under `~/.demarkus/firstcall/`; a record no session has used for about a week is removed when a later session writes its first. A session resumed after that is checked again, so it can be refused once more.

## Local state

The plugin's MCP launcher bootstraps the shared `demarkus-plugin` helper, which keeps its state under `~/.demarkus/`: the managed server, its token, `plugin-memory.conf`, and per-project soul bindings in `project-souls`. A binding is keyed by directory; a git worktree without its own row follows its main checkout's.

## Development

Runtime prompt files under `commands/`, `context/`, and `skills/` are generated from `plugins/prompt-source/`. Edit the canonical templates and run `cd tools && go run ./plugin-prompts write`; generated files are distribution artifacts.

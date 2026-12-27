# demarkus-knowledge

Connect Claude Code to an **organizational demarkus knowledge system**: a shared, versioned markdown catalog fronted by a demarkus knowledge gateway over HTTPS.

This is the broker-fronted, multi-writer counterpart to [`demarkus-memory`](../claude-code), which gives you a personal, local memory. The two are independent plugins and compose cleanly: install both and your memory becomes your private scratch space while the knowledge system is the shared, authoritative source of truth. Install just this one to work against your org's catalog without running a local server at all.

## Install

In Claude Code, from a terminal:

```text
/plugin marketplace add latebit-io/demarkus
/plugin install demarkus-knowledge@demarkus
/knowledge-join https://<your-broker>
```

Restart Claude Code and complete the OAuth prompt with your work identity. The server is registered at user scope, so every project sees it. Then `/knowledge` shows the root hub and the write policy; ordinary questions about shared subjects consult the catalog on their own. With `demarkus-memory` installed too, `/promote` lifts a ready note from your memory into the system through the `knowledge-promote` skill.

Requirements: macOS or Linux (the helper's installer is bash; Windows is not supported), `curl` and `tar`, and the `claude` CLI on `PATH` for the join.

## What it does

- **`/knowledge-join <broker-url>`**: validate an org broker (RFC 9728 metadata check), derive a server slug, register it with `claude mcp add -s user --transport http`, and record it so the publish gate covers it. Auth is Claude Code's own MCP OAuth flow against the broker; no tokens to paste or store locally.
- **`/knowledge`**: list the systems you've joined and show each one's `root` hub index and write policy, so the shared catalog is easy to navigate. The counterpart to `/soul`.
- **`/knowledge-doctor`**: read-only hygiene audit of a joined system, per world (orphans, broken links, dangling references, untagged and policy-noncompliant docs, secrets and personal data, ADR gaps).
- **`knowledge-promote` skill**: the curation cascade that lands a staged document in the catalog: triage (most content correctly stays personal), distill for a shared audience (stripping personal framing, secrets, PII), route to a **writable** world (via `mark_worlds` and each world's `world.md` descriptor), then `mark_promote` on the broker: `dry_run` checks the draft against the write grant, the world's policy, the style rules and the catalog (dedup by title and tags), a human gate capped by the destination's autonomy ceiling, `apply` publishes with provenance. It is the knowledge-side half of the promote bridge: the demarkus-memory plugin's `/promote` invokes it and applies the back-stamp; this side never writes the memory.
- **`knowledge-drift` skill**: once per substantive session in a repository, reports knowledge system documents its commits have outdated.
- **Standing guidance (SessionStart)**: a status line for you (`demarkus-knowledge: acme reachable`, a warning when the broker does not answer, `no system joined` before the first join) and, for the agent, each joined system with its broker's reachability and the rule that a system whose tools are absent is not connected. When a system is joined, sessions are steered to consult the shared catalog first for shared/org subjects, to navigate via the `root` hub and `mark://<world>/<path>` URLs, and (when a soul also exists) to keep the soul↔system lanes: draft in the soul, promote to the system when ready. On brokered systems `mark_lookup` with no `url` is one catalog lookup across every readable world, and the guidance prefers it over per-world lookup loops.
- **Publish tag-gate (Pre/PostToolUse)**: checks `tags` on writes to a joined system before the call leaves the session, so shared documents stay findable via `mark_lookup`. The server enforces the system's write policy (required tag axes, allowed values, required fields, strictness, secrets and personal data) on every write. The gate covers **only** registered knowledge systems; the local soul and unrelated demarkus servers are left untouched.
- **Consult-first check (PreToolUse)**: refuses a listed live source once per turn until the knowledge system has been read. Off until you list sources. See [Consult-first check](#consult-first-check).
- **Recall nudge (UserPromptSubmit)**: on a recall-style question about shared/org knowledge, a discreet reminder to check the catalog first. Silent unless a system is joined.

### Claude Cowork

Set up in Claude Code first, then work in either: `/knowledge-join` runs from a terminal session, since Cowork's shell and hooks run in a sandbox without `~/.demarkus` or the `claude` CLI. A Cowork session then reaches the broker through the user-scope server the join registered, or through a claude.ai connector (the broker's `/mcp` URL with OAuth) an admin adds. In Cowork the session hook injects the standing guidance, gates and nudges stay quiet, `/knowledge` and `/knowledge-doctor` work over the connected servers that offer `mark_worlds`, and `/knowledge-join` says to join from a terminal session. The `knowledge-promote` skill runs over MCP; the memory plugin's `/promote` that invokes it is terminal-only in Cowork for now.

## Consult-first check

An agent with a connector to a live source (an incident tracker, an issue tracker, chat search, monitoring) answers organizational questions from the connector and never reads what the knowledge system already records. The check makes it read the knowledge system first.

It is off until sources are listed. List them in `~/.demarkus/plugin-knowledge.consult-first`, one per line, a name and a pattern for its tool names:

```text
Incident tracker: mcp__incident_io__.*
Slack: mcp__.*Slack__slack_search_.*
```

- **Guidance.** Session guidance names the sources: "Incident tracker, Slack: knowledge system first, live source second for what changed since."
- **What is refused.** The first call to a listed tool in a turn, when the turn has no knowledge read yet: `mark_lookup`, `mark_fetch` or `mark_explore` on a server that is not a memory. The refusal names the source and tells the agent to look the subject up, then retry, or to retry at once when the session has no knowledge tool.
- **Once per turn.** After that one refusal, or after a knowledge read, every listed call in the turn passes, so a turn costs at most one lookup. A turn is a user prompt, shared by the subagents it starts; a background task's result starts a new one. The last 8 turns of a session keep their state, so turns that overlap do not reset each other.
- **Patterns.** A pattern is a Go regular expression matched against the whole tool name, `mcp__<server>__<tool>`. Repeat a name on several lines to give a source several patterns. List the tools that read or search; a listed tool that posts or edits is refused once per turn too. A `mark_*` tool is never refused. Blank lines and lines starting with `#` are skipped. Any other line that is not `Name: pattern`, or a pattern that does not compile, turns the whole check off and says so on the hook's stderr.
- **Off.** `DEMARKUS_CONSULT_FIRST=off`, or a list file holding only `off`. A branded plugin can ship its own list ([brands](../brands/README.md)); the file adds to it, and `off` silences both.
- **Fails open.** The call passes when no knowledge system is joined, when `demarkus-plugin` is missing or older than the check, when the host sends no turn id, or when `~/.demarkus/firstcall/` cannot be written. The hook only refuses: when it does not, it prints nothing and grants nothing, so the host's own approval rules decide.

Limits:

- Of several listed calls issued in one step, one is refused and the rest pass.
- The check sees that a knowledge read was issued in the turn, not that it succeeded or was on the subject.
- It cannot see which MCP servers a session has. A knowledge system joined on the machine but not connected in the session still costs one refusal per turn.
- A session keeps its last 8 turns. A turn still running after 8 newer ones (a long background task) is refused once more.

## Local helper

This plugin runs no local demarkus server. The session hook installs the shared `demarkus-plugin` helper (`scripts/bootstrap.sh`) for the gate, guidance and registry where the `claude` CLI is on `PATH`, so a sandboxed session downloads nothing. State under `~/.demarkus/`:

- `~/.demarkus/knowledge-systems`: one joined MCP server slug per line.
- `~/.demarkus/knowledge-urls`: the broker URL per slug, probed at session start.

It never **writes** the demarkus-memory plugin's files, so it stands alone. Its only touch of that state is **read-only**: it checks whether `~/.demarkus/plugin-memory.conf` exists, to tell whether a local memory is configured, so the memory↔system guidance only appears when it's relevant (and is simply omitted when it isn't).

Runtime prompt files under `commands/`, `context/`, and `skills/` are generated from `plugins/prompt-source/`. Edit the canonical templates and run `cd tools && go run ./plugin-prompts write`; generated files are distribution artifacts.

## Admin: publishing conventions

A knowledge system's org-wide policy and per-world template live on its guaranteed `root` hub under `mark://root/.well-known/demarkus/`. See [`examples/knowledge-system/`](examples/knowledge-system/) for the format an admin publishes; the server enforces the policy on every write and joined agents fetch and follow the template.

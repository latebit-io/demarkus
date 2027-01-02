# Memory

Your agent's memory: versioned markdown it writes as it works and reads before the next task. Private by default. Your own memory store is your **soul**; the `/soul-*` commands act on it.

- **Records** decisions, bug lessons, patterns, and a daily journal, unprompted.
- **Recalls** before substantive work, by subject, returning the section that answers.
- **Versions** every change. Nothing is overwritten.
- **Links** notes into a [graph](../graph/index.md) the agent can walk.
- **Travels**: local, on your own server, or hosted. Export any time.

## Install

| Agent | Install |
|---|---|
| Claude Code | `/plugin marketplace add latebit-io/demarkus` then `/plugin install demarkus-memory@demarkus` |
| Claude Cowork | Same marketplace (Customize, Plugins), install `demarkus-memory` |
| Cursor | Customize → Add Marketplace → Import from GitHub → `https://github.com/latebit-io/demarkus` (scope: User) → `demarkus-memory` → Add |
| OpenCode | Installer below, then restart |
| pi | `pi install git:github.com/latebit-io/demarkus-pi-memory` (pi before 0.99: `pi install npm:pi-mcp-adapter` first) |

```bash
opencode plugin add 'github:latebit-io/demarkus#main::path:plugins/opencode-memory'
```

The first session starts a local server, mints a token, wires the tools, and seeds the memory with a layout. Every plugin shares `~/.demarkus`, so every agent on the machine shares one memory.

In Cowork the tools run on the host and hooks are sandboxed: gates and nudges stay quiet, and setup commands (`/soul-init`, `/soul-join`, `/promote`) run from a terminal.

## What you see

Each session opens with a status line and a primer: the bound soul, the project, the last journal entry, and where the branch stands.

```text
demarkus: soul <store> · project <slug> · last journal <date> · <branch state>
```

Then the agent files as it goes:

| What | Where |
|---|---|
| A decision | `/<project>/adr/<NNNN>-<title>.md` |
| A bug lesson | `/<project>/debugging.md` |
| A pattern | `/<project>/patterns.md` |
| Architecture, roadmap, debt, plans | `/<project>/<topic>.md` |
| Session progress | `/<project>/journal/<YYYY-MM-DD>.md` |

Each project keeps a hub at `/<project>/index.md`; new documents link from it on first publish. The store's `/.well-known/demarkus/template.md` declares the layout.

### Which project

A git checkout is its repository's project, whatever its directory is called, so every worktree and clone resolves to one project root. Which soul holds that root is the checkout's binding, below. First match names the project:

| Source | Example |
|---|---|
| `git config demarkus.project <slug>` | `client-a-api` |
| The `origin` remote's repository name | `git@github.com:org/app.git` is `app` |
| A linked worktree's main checkout | `.worktrees/app.feat-12` is `app` |
| The directory name | anything outside git |

- A directory below the checkout's top level keeps its own name: `mono/packages/web` is `web`.
- Two unrelated repositories with one name share a root. Set `demarkus.project` in one of them; worktrees read it from the shared config.
- Bindings are per directory. A worktree with no binding of its own writes to its main checkout's soul; a separate clone has its own binding, so two clones can keep the same root in different souls.
- `/soul-default` binds the main checkout from anywhere in the repository and replaces the bindings its worktrees held, so they all follow it.
- A worktree of a repository whose git directory is kept apart from its checkout (`git init --separate-git-dir`) cannot be tied to that checkout: the session names no project and asks.
- A checkout that once had a root under its directory name gets an `Earlier root:` line at session start, naming where the older notes are.
- Repointing `origin` at a repository with another name moves the project to that name.

The plugin reads the repository's own `.git` files and never runs git for this; global git config is ignored.

## Recall

- `mark_lookup` finds by tag and title, or section text with `match=body`; sections holding at least half the words, and at least two, may follow full matches, with a note; English words like "the" and "where" do not count. A note names words that matched nothing in the scope and filter searched; reword or drop them. Another note counts sections left out for holding too few words and names the closest documents without a row: fetch any that fits, use fewer words, or search tags and titles. When fewer than 10 sections, or fewer than `limit` if that is less, are found, the best of those left out follow in a `Weak leads` table, one per document; not with `verbose`, and with a `budget` only those that still fit. With `match=body`, `path/match.go` matches `match` but not `match.go`. `wordings` takes up to three other ways to put the query, searches each and returns one table: with `match=body` a section holding every word of the query leads, then documents several wordings find, and notes name rows that hold only some words and any wording whose lookup failed. Use it when a first lookup finds nothing that fits. With a `budget` it returns the matching passages plus related documents.
- `mark_fetch` returns short documents whole and long ones as an outline; fetch `path.md#anchor` for one section. A `linked-from:` line names documents that supersede, amend or otherwise declare a relation to this one; `mark_lookup` with a `budget` shows it too.
- `mark_explore` orients around a document: outline, links, backlinks, siblings.
- `/<project>/.context` is a session primer: hub, newest journal entries, active work.

Ask "did we decide X?" and a nudge has the agent check memory before answering from context.

## Gates

Hooks and the store check every write. The refusal says what to fix.

| Gate | Default |
|---|---|
| Tags and importance | Warn |
| Writes to a soul other than the project's | Block |
| Style (one H1, summary, size) | Warn |
| Retention (deletes old versions) | Ask; the server also requires the `prune` permission, off by default |
| Secrets | Always refused |
| Personal data | Warn |
| Near-duplicate | Refused, naming the existing document; override with a reason |

Files changed but nothing journaled? An end-of-session nudge asks for an entry.

## Commands

| Command | Does |
|---|---|
| `/soul-context` | Restore where you left off |
| `/soul-journal` | Append to today's journal |
| `/soul` | Show the project's index |
| `/soul-doctor` | Audit hygiene: broken links, orphans, untagged docs, duplicates |
| `/soul-curate` | Reshape a document, or split one that outgrew a fetch |
| `/soul-archive` | Archive a document or directory, history kept |
| `/soul-status` | Diagnose the connection |
| `/soul-init` | Configure the local soul |
| `/soul-join` | Add a remote or hosted soul and bind it to the project |
| `/soul-default` | Pick which soul this project writes to |
| `/promote` | Lift a note into a [knowledge base](../knowledge/index.md) |
| `/promote-scan` | Find notes worth promoting |
| `/soul-refresh` | Pull shared copies back down |

The `remember` skill handles "remember this" and "what do we know about X".

## Remote and hosted memory

A soul need not be local.

- **Your own server.** `/soul-join <join-url>` adds it and binds the project. `demarkus-token join` builds the URL.
- **Hosted.** A knowledge system can also serve hosted memory: sign in and get a private world, one per person. Connect any MCP host to its `/mcp` URL. See [Memory gateway](../tools/memory-broker.md).
- **Export.** `demarkus okf export [-auth <token>] mark://<host>/ <dir>` saves every live document of a local or self-hosted soul, metadata included, as an OKF bundle that `demarkus okf import` reads back. The files are readable by other local users under the usual umask; to keep them private, create the directory first with `mkdir -m 700 <dir>`. Hosted memory has no self-serve export yet.

## Live example

This project keeps its own soul at `mark://soul.demarkus.io`: architecture, ADRs, debugging lessons, plans, and a daily journal, written by the agent that helps build it. Open to read in the browser at [soul.demarkus.io](https://soul.demarkus.io), or with `demarkus-tui mark://soul.demarkus.io/index.md`.

## Any MCP agent

No plugin for your agent? Run a server and point `demarkus-mcp` at it.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | bash
mkdir -p ~/memory
demarkus-token generate -label my-memory -paths "/**" -ops publish -tokens ~/memory/tokens.toml
demarkus-server -root ~/memory -tokens ~/memory/tokens.toml -port 6310
```

```json
{
  "mcpServers": {
    "demarkus-memory": {
      "command": "/path/to/demarkus-mcp",
      "args": ["-host", "mark://localhost:6310", "-token", "<raw-token>", "-insecure"]
    }
  }
}
```

Leave the directory empty; the agent builds the layout. Tell it the rules in your agent instructions: recall at start, tag every publish, journal at the end. For a remote server with real TLS, drop `-insecure`.

With `-host` set, `demarkus-mcp` also serves the plugin's commands as MCP prompts of the same names: `soul`, `soul-context`, `soul-journal`, `soul-doctor`, `soul-curate`, `soul-archive`, `promote`, `promote-scan` and `soul-refresh` (in Claude Desktop, the prompt picker). `promote` and `soul-refresh` reach a knowledge system added to the same host as its own MCP server.

## Related

- [Knowledge base](../knowledge/index.md)
- [Knowledge graph](../graph/index.md)
- [Glossary](../reference/glossary.md)
- [Docs Home](../index.md)

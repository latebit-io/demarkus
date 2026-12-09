---
layout: default
title: Memory
permalink: /memory/
redirect_from:
  - /soul/
  - /scenarios/agent-memory/
---

# Memory

The demarkus-memory plugin gives your agent notes that last between sessions.
Your agent writes down decisions, bug fixes, patterns, and a daily journal as it works,
without being asked, and looks up what it knows before it starts a task. It
reads only the section that answers, and when a question spans several notes,
it follows the [links between them](/graph/). Every past version is kept, so
you can see what changed and when.

Memory runs on your machine by default and can move to your own server or a
hosted one. We call an agent's memory its **soul**, which is why the commands
start with `/soul-`.

<div class="memory-demo memory-demo--wide">
  <img src="/assets/img/demo-memory.gif" alt="Claude Code fixes a double-charge bug and saves the decision to memory; in a new session the next day, asked about refunds, it looks up memory first and answers from that decision" />
  <p class="memory-demo-caption">A real Claude Code session, sped up: the agent fixes a bug and files the decision, then a fresh session the next day finds it</p>
</div>

## Install

In **Claude Code**:

```text
/plugin marketplace add latebit-io/demarkus
/plugin install demarkus-memory@demarkus
```

Install steps for Cowork, Cursor, OpenCode, and pi are on the
[install page](/install/#memory-for-your-agent).

The first session starts a local server, creates its access token, and sets up
a starting layout for your notes. All the plugins keep memory in
`~/.demarkus`, so every agent on your machine reads and writes the same notes.

The memory tools work in Cowork, but Cowork runs plugin hooks in a sandbox, so
the reminders and hook-based write checks stay quiet there. Run `/soul-init`,
`/soul-join`, `/soul-default`, `/soul-status`, `/promote`, `/promote-scan`, and
`/soul-refresh` from a terminal.

## What you see

Each session opens with a status line, and the agent gets a briefing on the
project, its last journal entry, and the state of your branch, so it picks up
where you left off.

```text
demarkus: soul <store> · project <slug> · last journal <date> · <branch state>
```

As it works, the agent files notes here:

| What | Where |
|---|---|
| A decision | `/<project>/adr/<NNNN>-<title>.md` |
| A bug lesson | `/<project>/debugging.md` |
| A pattern | `/<project>/patterns.md` |
| Architecture, roadmap, debt, plans | `/<project>/<topic>.md` |
| Session progress | `/<project>/journal/<YYYY-MM-DD>.md` |

Each project has an index at `/<project>/index.md`, and each new document is
linked from the nearest index when first published. The layout is set in the store's
`/.well-known/demarkus/template.md`, which you can edit.

## Recall

The agent searches its memory with these tools:

- `mark_lookup` finds notes by tag and title, or by section text with `match=body`. Given a `budget`, it also returns the matching passages and the documents related to them.
- `mark_fetch` returns a short document whole and a long one as an outline; `path.md#anchor` fetches one section.
- `mark_explore` shows a document's outline, links, backlinks, and the documents in the same folder.
- `/<project>/.context` briefs a new session with the project index, recent journal entries, and active work.

When you ask something like "did we decide X?", a reminder makes the agent
check its memory before answering from the conversation.

## Gates

Every write is checked before it lands. When one is refused, the message says
what to fix.

| Gate | Default |
|---|---|
| Tags and importance | Warn |
| Writes to a soul other than the project's | Block |
| Style (one H1, summary, size) | Warn |
| Retention (prunes history) | Ask |
| Secrets | Always refused |
| Personal data | Warn |
| Near-duplicate | Refused, naming the existing document; override with a reason |

If files changed during a session and nothing was journaled, the agent is
reminded to write an entry before the session ends.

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
| `/promote` | Lift a note into a [knowledge base](/knowledge/) |
| `/promote-scan` | Find notes worth promoting |
| `/soul-refresh` | Pull shared copies back down |

You can also say "remember this" or ask "what do we know about X?"; the
`remember` skill handles both.

## Remote and hosted memory

Memory doesn't have to live on your machine.

To use your own server, run `/soul-join <join-url>`. It adds the server and
binds the project to it; `demarkus-token join` builds the URL.

A [knowledge system](/knowledge/#run-one) can also host memory, giving each
person who signs in a private store. Add its `/mcp` URL as a connector in
Claude Desktop (Settings → Connectors → Add custom connector), ChatGPT
(Business, Enterprise, or Edu with Developer mode), Cursor, or Windsurf. In
Claude Code, run `/soul-join https://memory.example.com`.

To keep a copy, `demarkus okf export mark://<host>/ <dir>` saves a local or
self-hosted soul to files. It needs the `demarkus` [CLI](/install/), which the
plugin does not install. Hosted memory has no self-serve export yet.

## Live example

Demarkus is built with an AI agent, and that agent's memory is public. It holds
the project's architecture, design decisions, debugging lessons, plans, and a
daily journal, all written by the agent as it worked. Browse it to see what an
agent's memory looks like after months of real use.

Open **[soul.demarkus.io](https://soul.demarkus.io)** in the
[library](/library/), ask your agent to read `mark://soul.demarkus.io/index.md`,
or run `demarkus-tui mark://soul.demarkus.io/index.md` in a terminal.

## Any MCP agent

If your agent has no plugin, run a server and point `demarkus-mcp` at it.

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

Leave the directory empty and the agent builds the layout. Without a plugin,
nothing reminds the agent to use its memory, so tell it in your agent
instructions to check memory first, tag what it publishes, and write a journal
entry at the end. For a remote server with real TLS, drop
`-insecure`.

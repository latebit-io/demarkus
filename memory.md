---
layout: product
title: Agent memory
description: Keep a project journal and a record of your decisions. See how your agents use that history across sessions.
permalink: /memory/
redirect_from:
  - /soul/
  - /scenarios/agent-memory/
art: memory
anchor: memory
kicker: Agent memory
headline: Pick up where
accent: you left off.
intro: Your agent records what changed, what you tried, and why you chose a fix. When you start another session, even with a different agent, that history is there.
action: Install memory
action_url: /install/#memory-for-your-agent
action_icon: arrow
recording: memory
story_label: Memory in action
story_id: payment-retries
story_heading: One fix, two conversations
story: |
  The bank took a payment, but the app never got the confirmation. When the app tried again, the customer paid twice.

  Now the app sends the same payment reference both times, so the bank knows to charge only once. In a new chat about refunds, your agent recalls the fix and suggests using it there too.
story_link: Try it in two sessions
story_url: /install/#try-it-in-two-sessions
video_title: Claude Code recalls a payment fix
caption: Watch Claude Code save the fix and find it again in a new chat. Playback is sped up.
next_text: Share a decision with your team
next_url: /knowledge/
---

## Set up memory
{: #install }

[Install the plugin for your agent](/install/#memory-for-your-agent). It sets
up a local server and an access token for you. All the plugins use the same
folder, `~/.demarkus`.

Your **soul** is the personal memory your agents share. Demarkus organizes
your knowledge documents by project. Each project has its own journal,
index, and record of decisions.

**Using Claude Cowork?** You can save and search documents there. Cowork runs
plugin hooks in a sandbox, so automatic reminders and the checks those hooks
run are unavailable. Open Claude Code in a terminal for `/soul-init`,
`/soul-join`, `/soul-default`, `/soul-status`, `/promote`, `/promote-scan`,
and `/soul-refresh`.

## What your agent saves
{: #what-you-see }

At the start of a session, the plugin tells your agent which project you’re
in, what changed on your branch, and where to find the last journal entry.
In agents that support status messages, you’ll see a line like this.

```text
demarkus: soul <store> · project <slug> · last journal <date> · <branch state>
```

| Knowledge document | Where to find it |
|---|---|
| Why you made a decision | `/<project>/adr/<NNNN>-<title>.md` |
| What fixed a bug | `/<project>/debugging.md` |
| A pattern to use again | `/<project>/patterns.md` |
| A project plan | `/<project>/plans/<name>.md` |
| Architecture or technical debt | `/<project>/architecture.md` or `/<project>/debt.md` |
| What you worked on today | `/<project>/journal/<YYYY-MM-DD>.md` |

Start at `/<project>/index.md` to browse a project. Demarkus links new
documents from the nearest index. To change how your agent organizes them,
edit `/.well-known/demarkus/template.md` in your soul.

## How your agent recalls a decision
{: #recall }

Ask “Why do we release on Tuesdays?” Your agent can search your project
for “release schedule,” find the decision, and read the section that
explains why the team chose Tuesday.

| Tool or path | What it finds |
|---|---|
| `mark_lookup` | Titles and tags, or passages with `match=body`. Set a `budget` to include excerpts and related documents. |
| `mark_fetch` | A short document, an outline of a long one, or a single section at `path.md#anchor` |
| `mark_explore` | Headings, links in both directions, and other documents in the same folder |
| `/<project>/.context` | The project index, recent journal entries, and work in progress |

## Checks before saving
{: #gates }

Demarkus checks each document before saving it. If a check fails, your
agent gets a message explaining what to fix.

| Check | What happens by default |
|---|---|
| Missing tags or importance | Your agent gets a warning. |
| A different project memory is selected | The save stops. Check `/soul-default`. |
| Title, summary, or length needs work | Your agent gets a warning. |
| A change would remove old versions | Demarkus asks for confirmation. |
| A secret is detected | Demarkus blocks the save. |
| Possible personal data | Your agent gets a warning. |
| A similar document exists | Demarkus links to the original. Update it or explain why you need both. |

If you’ve changed files and your agent hasn’t recorded the work, the
plugin reminds it to update the journal before the session ends.

## Commands

For everyday use, just say “Remember this” or “When do we release
updates?” Use a command when you want a specific action.

In Codex, use the full skill name. For example, type
`$demarkus-memory:soul-context` for `/soul-context`.

| Command | What it does |
|---|---|
| `/soul-context` | Catch up on the last session |
| `/soul-journal` | Add an entry to today’s journal |
| `/soul` | Open the project index |
| `/soul-doctor` | Find broken links, unlinked documents, missing tags, and duplicates |
| `/soul-curate` | Reorganize a document or split it into shorter ones |
| `/soul-archive` | Archive a document or folder and keep its history |
| `/soul-status` | Check the connection and see how to fix problems |
| `/soul-init` | Set up local memory |
| `/soul-join` | Connect a project to memory on a server |
| `/soul-default` | Choose which soul this project uses |
| `/promote` | Draft a knowledge document for your [team’s knowledge base](/knowledge/) |
| `/promote-scan` | Find project knowledge worth sharing with your team |
| `/soul-refresh` | Update your local copies of shared documents |

## Using another server
{: #remote-and-hosted-memory }

**Your own server.** Use `demarkus-token join -host <host> -token <token>`
with your server’s hostname and access token. Keep the resulting URL private
because it contains the token. In your agent, run `/soul-join <join-url>`
to connect the current project.

**Hosted memory.** Your organization can host your personal memory
through its [knowledge system](/knowledge/#run-one). Ask for your memory
server’s address.

- In Claude Code, replace the example address in `/soul-join https://memory.example.com` with yours.
- In Claude Desktop, open **Settings → Connectors → Add custom connector** and enter the address ending in `/mcp`.
- Use the same `/mcp` address in Cursor, Windsurf, or ChatGPT with Developer mode on Business, Enterprise, or Edu.

## <span id="export-your-notes">Export your knowledge documents</span>
{: #export-your-knowledge-documents }

[Install the command-line tools](/install/#binaries) to export documents
from a local or self-hosted server as [Markdown files with metadata](/reference/markdown/#open-knowledge-format-okf-compatibility).
For private documents, set `DEMARKUS_AUTH` to your read token first. Choose a
new folder and make it private before exporting.

For a local server with a self-signed certificate, use its port in place
of `6309` if it differs.

```bash
mkdir -m 700 ~/demarkus-export &&
  demarkus okf export --insecure mark://127.0.0.1:6309/ ~/demarkus-export
```

For a server with a trusted certificate, use
`demarkus okf export mark://<host>/ <private-folder>`. Hosted memory doesn’t
yet offer a self-service export.

## Browse a real project
{: #live-example }

Our [public project memory](https://soul.demarkus.io) includes design
decisions, bug fixes, and a daily journal. Explore it in the [library](/library/)
or ask your agent to open `mark://soul.demarkus.io/index.md`.

From a terminal, run `demarkus-tui mark://soul.demarkus.io/index.md`.

## Connect an agent without a plugin
{: #any-mcp-agent }

If your agent supports the Model Context Protocol (MCP), you can connect
it directly. [Install the server and client tools](/install/#binaries).
The installer starts a service on port 6309. To keep your agent’s memory separate,
run a second server on port 6310 that only accepts local connections.
Keep the token the generator prints for the next step.

```bash
mkdir -p ~/memory
demarkus-token generate -label my-memory -paths "/**" -ops read,publish -tokens ~/memory/tokens.toml
demarkus-server -root ~/memory -tokens ~/memory/tokens.toml -listen 127.0.0.1 -port 6310
```

In your agent’s MCP settings, replace the executable path and token below.
Use `-insecure` only for this local server with its self-signed certificate.

```json
{
  "mcpServers": {
    "demarkus-memory": {
      "command": "/path/to/demarkus-mcp",
      "args": ["-host", "mark://127.0.0.1:6310", "-token", "<raw-token>", "-insecure"]
    }
  }
}
```

Without the plugin, give your agent a standing instruction to check
project memory before answering, tag new documents, and update the
journal at the end of each session.

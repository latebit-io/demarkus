---
layout: product
title: Agent memory
description: See how Demarkus saves decisions and fixes as project notes your agent can find in a new chat, even when you switch agents.
permalink: /memory/
redirect_from:
  - /soul/
  - /scenarios/agent-memory/
art: memory
anchor: memory
kicker: Agent memory
headline: Pick up where
accent: you left off.
intro: Demarkus saves project decisions and bug fixes as Markdown notes on your computer. Even if you switch agents, you can ask what changed and why.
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
story_link: Try it in two chats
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

Your collection of notes is called a **soul**. That’s where commands like
`/soul-context` and `/soul-journal` get their names.

**Using Claude Cowork?** You can save and find notes there. Cowork runs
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

| Note | Where to find it |
|---|---|
| Why you made a decision | `/<project>/adr/<NNNN>-<title>.md` |
| What fixed a bug | `/<project>/debugging.md` |
| A pattern to use again | `/<project>/patterns.md` |
| Architecture, plans, or technical debt | `/<project>/<topic>.md` |
| What you worked on today | `/<project>/journal/<YYYY-MM-DD>.md` |

Start at `/<project>/index.md` to browse a project. Demarkus links each new
note from the nearest index. To change how your agent organizes notes, edit
`/.well-known/demarkus/template.md` in your memory.

## How your agent finds a note
{: #recall }

Ask “Why do we release on Tuesdays?” The plugin reminds your agent to
check its notes. It can search for a phrase, read one section, or follow
links back to the original decision.

| Tool or path | What it finds |
|---|---|
| `mark_lookup` | Titles and tags, or passages with `match=body`. Set a `budget` to include excerpts and related notes. |
| `mark_fetch` | A short note, an outline of a long one, or a single section at `path.md#anchor` |
| `mark_explore` | Headings, links in both directions, and other notes in the same folder |
| `/<project>/.context` | The project index, recent journal entries, and work in progress |

## Checks before saving
{: #gates }

Demarkus checks each note as your agent saves it. If a check stops the
save, the message tells your agent what to fix.

| Check | What happens by default |
|---|---|
| Missing tags or importance | Your agent gets a warning. |
| A different project memory is selected | The save stops. Check `/soul-default`. |
| Title, summary, or length needs work | Your agent gets a warning. |
| A change would remove old versions | Demarkus asks for confirmation. |
| A secret is detected | Demarkus refuses to save the note. |
| Possible personal data | Your agent gets a warning. |
| Another note covers the same ground | Demarkus points to that note. Update it or explain why you need both. |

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
| `/soul-doctor` | Find broken links, unlinked notes, missing tags, and duplicates |
| `/soul-curate` | Reorganize a note or split a long one into smaller notes |
| `/soul-archive` | Archive a note or folder and keep its history |
| `/soul-status` | Check the connection and see how to fix problems |
| `/soul-init` | Set up local memory |
| `/soul-join` | Connect a project to memory on a server |
| `/soul-default` | Choose where this project saves notes |
| `/promote` | Prepare a note for your [team’s knowledge base](/knowledge/) |
| `/promote-scan` | Find notes your team might find useful |
| `/soul-refresh` | Update your local copies of shared notes |

## Using another server
{: #remote-and-hosted-memory }

**Your own server.** Use `demarkus-token join -host <host> -token <token>`
with your server’s hostname and access token. Keep the resulting URL private
because it contains the token. In your agent, run `/soul-join <join-url>`
to connect the current project.

**Hosted memory.** Your organization can give you a notebook of your own
through its [knowledge system](/knowledge/#run-one). Ask for your memory
server’s address.

- In Claude Code, replace the example address in `/soul-join https://memory.example.com` with yours.
- In Claude Desktop, open **Settings → Connectors → Add custom connector** and enter the address ending in `/mcp`.
- Use the same `/mcp` address in Cursor, Windsurf, or ChatGPT with Developer mode on Business, Enterprise, or Edu.

## Export your notes

[Install the command-line tools](/install/#binaries) to save local or
self-hosted notes as [Markdown files with metadata](/reference/markdown/#open-knowledge-format-okf-compatibility).
For private notes, set `DEMARKUS_AUTH` to your read token first. Choose a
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

We use Demarkus to build Demarkus. Our agent’s [public
notebook](https://soul.demarkus.io) includes design decisions, debugging
notes, and a daily journal. Read it in the [library](/library/) or ask
your agent to open `mark://soul.demarkus.io/index.md`.

From a terminal, run `demarkus-tui mark://soul.demarkus.io/index.md`.

## Connect an agent without a plugin
{: #any-mcp-agent }

If your agent supports the Model Context Protocol (MCP), you can connect
it directly. [Install the server and client tools](/install/#binaries).
The installer starts a service on port 6309. To keep your notes separate,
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

Your agent can organize the notes when you start. Without the plugin,
give it a standing instruction to check memory before answering, tag new
notes, and update the journal at the end of each session.

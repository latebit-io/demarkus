---
layout: default
title: Knowledge Base
permalink: /knowledge/
redirect_from:
  - /scenarios/knowledge-system/
  - /how-it-works/
---

# Knowledge base

When someone's agent works out why the billing service retries, or why a
migration was done the way it was, they can promote that note, and every other
agent and person on the team can find it. People and agents read and write the
same documents, and everyone signs in with your company login.

Each team gets its own space, called a world, with its own access, and one
search covers every world you can read. Notes come up from your agents' memory,
and by default a person approves each one before it is shared. Every write is
checked against the tags you require, and the server refuses secrets and
near-duplicates. Links between documents, across teams too, form one
[knowledge graph](/graph/), and people read it all in the browser, in the
[library](/library/).

## How knowledge flows

```text
  agent ──record──▶ MEMORY ──/promote──▶ KNOWLEDGE BASE ──▶ LIBRARY
    ▲               private   review     shared            people
    └───────────────── consult first ◀──────────┘
```

The agent drafts in [memory](/memory/) as it works. When a note is something
others should rely on, `/promote` moves it up. Before answering a question about
something the team shares, the agent checks the knowledge base first.

## Join

Install the knowledge plugin next to the memory plugin.

| Agent | Install |
|---|---|
| Claude Code, Cowork | `/plugin install demarkus-knowledge@demarkus` |
| Cursor | Plugins panel → `demarkus-knowledge` → Add |
| OpenCode | Installer below, then restart |
| pi | `pi install git:github.com/latebit-io/demarkus-pi-knowledge` |

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/plugins/opencode-knowledge/install.sh | bash
```

Then join your system and sign in through the browser:

```text
/knowledge-join https://knowledge.example.com
```

You don't run a server or copy a token; your login decides which worlds you
can see. In Cowork, join from a terminal, or have an admin add the system's
`/mcp` URL as a connector.

To try it, join our live system with
`/knowledge-join https://knowledge.demarkus.io`.

## Day to day

Your agent searches every world you can read in one call (`mark_lookup_all`).
If a world can't be reached, the result says so instead of quietly leaving it
out. `/knowledge` lists the systems you have joined and their index pages.

To share a note, run `/promote <path>`. The agent first checks that the note
is worth sharing. It then rewrites it for the team without personal framing,
secrets, or personal data, checks for a duplicate, tags it to your taxonomy, and
picks a world you can write to. You see
a dry run and approve it before anything is published. Each world decides how
much an agent may do without asking.

<div class="memory-demo memory-demo--wide">
  <img src="/assets/img/demo-promote.gif" alt="Claude Code promotes a decision from its memory: it checks the target world, drafts the shared copy, asks for approval with the target path, then publishes it to the latebit world and marks the memory copy as promoted" />
  <p class="memory-demo-caption">Promoting a decision from memory to the team, sped up: a dry run, your approval, then the publish</p>
</div>

`/soul-refresh` brings the shared version back into your memory; the knowledge
base copy is the authoritative one. `/knowledge-doctor` finds orphaned documents,
broken links, untagged or off-policy documents, secrets, and duplicates.

## Policy

Your rules live in the root world, under `mark://root/.well-known/demarkus/`.
`policy.md` sets the required tags and their allowed values, `template.md` the
layout, and `style.md` the writing style. Agents read the policy and template
before they publish, and the server enforces the policy on every write. A team's
world can only tighten the root's rules.

| Check | On a bad write |
|---|---|
| Required tags and fields | Warn, ask, or block, as the policy sets |
| Secrets | Refused, with the rule and line named; cannot be overridden |
| Personal data | Refused by default; a reviewed false positive lands with a reason |
| Near-duplicate | Refused, naming the document that holds it; update that one, or override with a reason |
| Style | Notes on the result |

## Run one

Run your own knowledge system on Kubernetes, with documents in Google Cloud
Storage. People sign in with the identity provider you already use, each team
gets its own world with its own access, and any agent that supports remote MCP
servers with sign-in can connect.

Adding a team takes a storage bucket and one entry in the Helm values file. Run
as many copies as you need for load or uptime; there is no database to manage.
[Install →](/install/stack/)

Turn on **hosted memory** to give each person who signs in a private memory
they can use from Claude Desktop, ChatGPT, Cursor, and other MCP hosts.
[Connecting →](/memory/#remote-and-hosted-memory)

---
layout: default
title: Knowledge Base
description: Connect an agent to your team’s knowledge base, search shared decisions, and turn a private note into a reviewed team document.
permalink: /knowledge/
redirect_from:
  - /scenarios/knowledge-system/
  - /how-it-works/
---

# Knowledge base

A Demarkus knowledge base lets teammates and their agents search the same
versioned notes. When you figure out why a service retries a payment, share the
decision once. The next person can find it through their agent or read the
source in the [library](/library/).

Each team gets a space called a **world**. Sign in with your company account
to search all the worlds you can read. Links between notes form a
[knowledge graph](/graph/) that can span teams.

## How knowledge flows

1. Your agent saves a working note in [memory](/memory/).
2. You ask it to share the note. It drafts a version for the team and checks for duplicates.
3. By default, you review the draft before it goes into the knowledge base. Teammates with access can then find it.

## Join

Choose your agent to add the knowledge plugin alongside [memory](/install/).
To use knowledge on its own, follow the linked plugin guide.

Replace `https://knowledge.example.com` with your team’s address, or use
`https://knowledge.demarkus.io` to try the public Demarkus system.

{% include quick-start.html plugin="knowledge" %}

## Day to day

Your agent searches every world you can read in one call (`mark_lookup_all`).
If a world can't be reached, the result says so instead of quietly leaving it
out. `/knowledge` lists the systems you have joined and their index pages.

To share a note, run `/promote <path>` or, in Codex, `$demarkus-memory:promote <path>`.
The agent first checks that the note
is worth sharing. It then rewrites it for the team without personal framing,
secrets, or personal data, checks for a duplicate, tags it to your taxonomy, and
picks a world you can write to. You see
a dry run and approve it before anything is published. Each world decides how
much an agent may do without asking.

{% include demo.html name="promote" title="Sharing a decision from memory" description="Claude Code prepares a team copy, asks for approval, then publishes the decision. Recorded at increased speed." %}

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

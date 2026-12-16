---
layout: default
title: Team knowledge base
description: Connect your agent to your team’s notes. Find decisions across projects, review a draft, and share a note from your own memory.
permalink: /knowledge/
redirect_from:
  - /scenarios/knowledge-system/
  - /how-it-works/
---

# Team knowledge base
{: #knowledge-base }

A teammate asks “Why do payment retries use the same request ID?” If you’ve
shared the decision in Demarkus, they can ask their agent or read the
original note in the [library](/library/).

Each team can have its own space, called a **world**. Sign in with your
work account and your agent can search all the spaces you have access to.
[Links between notes](/graph/) help you follow a decision from one team
to another.

## From a private note to a team decision
{: #how-knowledge-flows }

1. As you work, your agent saves a note in [your project memory](/memory/).
2. Ask it to share the decision with your team. It drafts a version for other readers and checks whether someone has already written about it.
3. Review the draft and where it will go. Once published, it’s available to teammates with access to that space.

## Connect your agent
{: #join }

If you already use [the memory plugin](/install/), choose your agent below
to add the knowledge plugin. To set up only the knowledge plugin, open
the plugin guide under your agent’s instructions.

In the join command, replace `https://knowledge.example.com` with the
address your team gave you. You can also try our public knowledge base at
`https://knowledge.demarkus.io`.

{% include quick-start.html plugin="knowledge" %}

## Find and share notes
{: #day-to-day }

**Find an answer.** Try “What has the payments team decided about retries?
Show me the original note.” Your agent searches the spaces you can read
with `mark_lookup_all`. If one is unavailable, the results say which one.
Run `/knowledge` to see your connections and their indexes.

**Share a note.** Run `/promote <path>` or, in Codex,
`$demarkus-memory:promote <path>`. Your agent prepares a draft, removes
personal details, checks for secrets and duplicates, and suggests tags
and a destination. By default, you approve the draft before it goes out.
Each team can set its own review rules.

{% include demo.html name="promote" title="Sharing a decision from memory" description="Claude Code drafts a team note and waits for approval before publishing it. We’ve sped up the recording." %}

**Keep your copy up to date.** Once your team edits a shared note, the
knowledge base holds the current version. Use `/soul-refresh` to bring those
changes back into your own notes.

Use `/knowledge-doctor` to find broken links, notes with no links to them,
missing tags, possible secrets, duplicates, and policy issues.

## Team rules
{: #policy }

Administrators set the organization’s rules in
`mark://root/.well-known/demarkus/`. Put required tags and allowed values
in `policy.md`, the document layout in `template.md`, and writing guidelines
in `style.md`. A team can add stricter rules in its own space.

Agents read the policy and template before they publish. The server
checks every update.

| Check | What happens if there’s a problem |
|---|---|
| Required fields and tags | The policy decides whether to warn, ask, or stop the update. |
| Secrets | The server blocks the update and identifies the rule and line. Remove the secret to continue. |
| Personal data | The server blocks the update by default. If it’s a false alarm, review it and give a reason to proceed. |
| Duplicate notes | The server points to the existing note. Update it or explain why you need both. |
| Writing style | The result includes suggestions. |

## Host a knowledge base
{: #run-one }

[Set up a knowledge system on Kubernetes](/install/stack/) to use your own
sign-in provider and give each team its own space. Each space keeps its notes
and history in a Google Cloud Storage bucket. To add a team, create a bucket
and add an entry to your Helm values file.

You can also turn on [hosted memory](/memory/#remote-and-hosted-memory) so
each person gets a private notebook they can use from Claude Desktop,
ChatGPT, Cursor, or another compatible agent.

---
layout: product
title: Team knowledge base
description: Connect your agent to your team’s notes. Find decisions across projects, review a draft, and share a note from your own memory.
permalink: /knowledge/
redirect_from:
  - /scenarios/knowledge-system/
  - /how-it-works/
art: knowledge
anchor: knowledge-base
kicker: Team knowledge
headline: Solve it once.
accent: Share the answer.
intro: Turn a private note into a guide your teammates can find. They can ask their agent a question or read the original decision in the library.
action: Connect your agent
action_url: "#join"
action_icon: arrow
recording: promote
story_id: how-knowledge-flows
story_label: From your notes to your team
story_heading: Why do retries use the same ID?
story: |
  You’ve just fixed a double charge. Ask your agent to share the fix. It checks for an existing note and drafts an explanation for your team.

  Review the wording and choose where to publish. The next person working on payments can find the answer and see why it matters.
story_link: See how sharing works
story_url: "#day-to-day"
video_title: Sharing a decision from memory
caption: Claude Code drafts a note and waits for approval before publishing it. Playback is sped up.
next_text: See how decisions connect
next_url: /graph/
---

## Find and share notes
{: #day-to-day }

Each team can have its own space, called a **world**. Sign in with your work
account to read the spaces you have access to. Open the [library](/library/)
to browse them or [follow links](/graph/) between teams.

**Find an answer.** Try “What has the payments team decided about retries?
Show me the original note.” Your agent searches the spaces you can read
with `mark_lookup_all`. If one is unavailable, the results say which one.
Run `/knowledge` to see your connections and their indexes.

**Share a note.** From [your own memory](/memory/), run `/promote <path>` or, in Codex,
`$demarkus-memory:promote <path>`. Your agent prepares a draft, removes
personal details, checks for secrets and duplicates, and suggests tags
and a destination. By default, you approve the draft before it goes out.
Each team can set its own review rules.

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

---
layout: product
title: Team knowledge base
description: Search your team’s knowledge documents. Turn a fix from your project memory into a guide your teammates and their agents can use.
permalink: /knowledge/
redirect_from:
  - /scenarios/knowledge-system/
  - /how-it-works/
art: knowledge
anchor: knowledge-base
kicker: Team knowledge
headline: Solve it, learn it, create it.
accent: Share it
intro: When you fix a bug, your agent can turn the solution into a guide. A teammate who runs into the same problem can ask their own agent what worked.
action: Connect your agent
action_url: "#join"
action_icon: arrow
recording: promote
story_id: how-knowledge-flows
story_label: From personal memory to team knowledge
story_heading: Share what fixed the double charge
story: |
  A customer paid twice when the app retried a payment. You fixed the problem by reusing the same payment reference on every attempt. Ask your agent to turn that decision into a guide for your team.

  You review the draft and choose where to publish it. A teammate working on refunds can now find the same solution.
story_link: See how sharing works
story_url: "#day-to-day"
video_title: Sharing a decision from memory
caption: Claude Code drafts a knowledge document and waits for approval before publishing it. Playback is sped up.
next_text: See how decisions connect
next_url: /graph/
---

## Find and share knowledge documents
{: #day-to-day }

Each team can have its own space, called a **world**. Sign in with your work
account to read the spaces you have access to. Open the [library](/library/)
to browse them or [follow links](/graph/) between teams.

**Find an answer.** Try “Why do we release updates on Tuesdays?
Show me where we decided that.” Your agent searches the spaces you can read
with `mark_lookup_all`. If one is unavailable, the results say which one.
Run `/knowledge` to see your connections and their indexes.

**Share a document.** From [your own memory](/memory/), run `/promote <path>` or, in Codex,
`$demarkus-memory:promote <path>`. Your agent prepares a draft, removes
personal details, checks for secrets and duplicates, and suggests tags
and a destination. By default, you approve the draft before it goes out.
Each team can set its own review rules.

**Keep your copy up to date.** If a teammate edits a shared document,
the current version lives in the team’s world. Use `/soul-refresh` to
bring those changes back into your soul.

Use `/knowledge-doctor` to find broken links, unlinked documents,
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
| Duplicate documents | The server points to the original. Update it or explain why you need both. |
| Writing style | The result includes suggestions. |

## Host a knowledge base
{: #run-one }

[Set up a knowledge system on Kubernetes](/install/stack/) to use your own
sign-in provider and give each team a world. Each world stores its documents
and version history in a Google Cloud Storage bucket. To add a team, create a bucket
and add an entry to your Helm values file.

With [hosted memory](/memory/#remote-and-hosted-memory), each person has
private project memory they can use from Claude Desktop, ChatGPT, Cursor,
or another compatible agent.

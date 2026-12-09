---
layout: default
---

Your AI agent forgets everything when the session ends. Next session you
explain the project again, and it rediscovers what it already worked out last
week. Demarkus gives it a memory. The agent writes down decisions, fixes, and how
your code fits together while it works, and looks them up before the next task.
You can promote the useful notes to a knowledge base your team runs, where
every teammate's agent can find them.

## Start here

Install the plugin and start a new session. It runs a local server for you, so
there is nothing to set up. In **Claude Code**:

```text
/plugin marketplace add latebit-io/demarkus
/plugin install demarkus-memory@demarkus
```

Cursor, Cowork, OpenCode, and pi have [plugins](/install/) too, and all of them
share one memory on your machine.

<div class="tiers">
  <div class="tier">
    <p class="tier-kicker">Memory</p>
    <h3>Stop re-explaining your project</h3>
    <p>Your agent writes down decisions, bug fixes, and patterns as it works, and reads them back before each new task.</p>
    <p class="tier-links"><a href="/memory/">Memory →</a></p>
  </div>
  <div class="tier">
    <p class="tier-kicker">Knowledge base</p>
    <h3>Share what one agent learns</h3>
    <p>When one person's agent works something out, everyone's agent can use it. You approve what gets shared, and the server refuses secrets and near-duplicates.</p>
    <p class="tier-links"><a href="/knowledge/">Knowledge →</a></p>
  </div>
  <div class="tier">
    <p class="tier-kicker">Graph</p>
    <h3>Answers come with context</h3>
    <p>Notes link to each other, so when a question spans several notes, the agent can follow the links to the rest. People browse the same notes in the library.</p>
    <p class="tier-links"><a href="/graph/">Graph →</a></p>
  </div>
</div>

<div class="memory-demo memory-demo--wide">
  <img src="/demarkus-soul-graph.svg" alt="Knowledge graph of soul.demarkus.io: 261 documents and 840 edges, clustered by prefix, with typed relations highlighted" />
  <p class="memory-demo-caption">The memory of the agent that builds Demarkus, and how its notes link together</p>
</div>

## How it works

```text
  agent ──record──▶ MEMORY ──/promote──▶ KNOWLEDGE BASE ──▶ LIBRARY
    ▲               private     review     shared, governed    people
    └──────────── recall · consult · follow the graph ◀────────┘
```

As it works, the agent saves each kind of note in its own file, and it searches
them before it starts something new. It reads only the section that answers
instead of whole files. When a note would help others, `/promote` rewrites it
for the team and asks you before sharing it. Every change is kept along with who
made it, so you can always trace how a decision came to be.

<div class="memory-demo memory-demo--wide">
  <img src="/assets/img/demo-memory.gif" alt="Claude Code fixes a double-charge bug and saves the decision to memory; in a new session the next day, asked about refunds, it looks up memory first and answers from that decision" />
  <p class="memory-demo-caption">A real Claude Code session, sped up: the agent fixes a bug and files the decision, then a fresh session the next day finds it</p>
</div>

## See it working

Demarkus is built with an AI agent that uses it, and that agent's memory is
public at **[soul.demarkus.io](https://soul.demarkus.io)**. Read its
architecture notes, decisions, bug lessons, and daily journal in the browser.
[More →](/memory/#live-example)

To try the team side, install the [demarkus-knowledge plugin](/knowledge/#join),
run `/knowledge-join https://knowledge.demarkus.io`, and sign in.

## Where your data lives

Memory stays on your machine, untracked, unless you move it. You can host a
server yourself, or run a knowledge system for your company on Kubernetes, with
documents in Google Cloud Storage. Notes are stored as markdown and served over
an open protocol, the [Mark Protocol](/about/), so they stay readable without
Demarkus. The `demarkus` [CLI](/install/) exports local or self-hosted memory to
files with `demarkus okf export`.

[Install →](/install/) · [Docs →](/reference/) · [GitHub →](https://github.com/latebit-io/demarkus)

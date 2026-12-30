---
layout: product
title: The knowledge graph
description: Explore the links between knowledge documents. Trace a fix back to the decision behind it and see which other projects depend on it.
permalink: /graph/
art: graph
anchor: the-knowledge-graph
kicker: Knowledge graph
headline: Trace a change
accent: back to its source.
intro: Start with a bug report and follow the links to the fix and the design decision behind it. You and your agent can trace the same path.
action: Explore the map
action_url: "#project-map"
action_icon: arrow
more: How links work
more_url: "#how-links-are-tracked"
next_text: Browse the library
next_url: /library/
---

## Explore the graph
{: #see-it }

- **In the [library](/library/#see-the-graph)**, choose **Map** for an overview of a world. From a document, choose **Graph** to see links to and from it.
- **In the [terminal browser](/reference/tui-keybindings/)**, press `d` for outgoing links or `r` for backlinks and other relationships. In either view, press `t` for the full map.
- **In a chat**, ask “Which decisions depend on this one? Show me the sources.” Your agent can use `mark_explore` to list what links to it.

## How knowledge documents connect
{: #how-links-are-tracked }

Add a [Markdown link](/reference/markdown/#link-graph) from one document to
another. Demarkus records the link text, which section it came from, and
how often it appears. The server lists links between the documents it
stores, so one agent’s links are there for the next.

Demarkus links each new document from the nearest index. If there’s no
index, you’ll see a message. Run `/soul-doctor` on your project memory or
`/knowledge-doctor` on your team’s knowledge base to find broken links,
missing indexes, and documents with no incoming links.

## Explain a relationship
{: #typed-relations }

To explain *how* two documents relate, add a field that starts with `rel-`
to the [document’s metadata](/reference/markdown/#publisher-metadata).

```text
rel-supersedes: /adr/0002-metadata-alignment.md
rel-depends-on: /architecture.md, mark://other-world/spec.md
```

This decision replaces an earlier one and depends on two documents.
You can choose your own relationship names. Demarkus keeps these
relationships separate from ordinary links between the same documents.

## How agents follow links
{: #how-the-agent-uses-it }

Your agent uses the graph progressively. It reads one document, sees what
it links to, and opens only what it needs next. If another document names
a relationship to the one it’s reading, your agent also sees a
`linked-from` line:

```text
linked-from: /adr/0007-metadata-rules.md (supersedes)
```

When a newer decision says it replaces an older one, an agent reading
the older one finds out without having to ask.

| Tool | When to use it |
|---|---|
| `mark_lookup` | Search by title, tag, or text. A `budget` adds excerpts and related documents. |
| `mark_fetch` | Read a document, its links, and up to three `linked-from` entries. |
| `mark_explore` | See what links to a document before you change it. A `depth` follows more links. |

## Links between teams
{: #across-worlds }

In a [team knowledge base](/knowledge/), Support’s staffing plan can link
to a release guide in Engineering’s world. The server builds a map across
worlds and publishes it in the shared hub under `/graph.md` and `/graph/worlds/`.

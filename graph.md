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
- **In a chat**, ask “Which decisions depend on this one? Show me the sources.” With the full `demarkus-mcp` tool set, run `mark_graph` first. `mark_graph_export` returns a Markdown map. `mark_graph_publish` publishes it to `/graph.md`.

## How knowledge documents connect
{: #how-links-are-tracked }

Add a [Markdown link](/reference/markdown/#link-graph) from one document to
another. When you publish, Demarkus records the link text, which section
it came from, and how often it appears. The graph stays on disk between
sessions.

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

| Tool | When to use it |
|---|---|
| `mark_lookup` | Find a starting point by title, tag, or text. Set a `budget` to include excerpts and related documents. |
| `mark_explore` | Read the outline and see links, backlinks, and other documents in the same folder. |
| `mark_backlinks` | Find documents that link here and check that the links still work. |
| `mark_graph` | Follow links and named relationships up to a depth you choose. |

## Links between teams
{: #across-worlds }

In a [team knowledge base](/knowledge/), Support’s staffing plan can link
to a release guide in Engineering’s world. The server builds a map across
worlds and publishes it in the shared hub under `/graph.md` and `/graph/worlds/`.

---
layout: default
title: The knowledge graph
description: Follow the links between a bug fix, the decision behind it, and the notes that depend on it. Explore the graph from a browser, terminal, or agent.
permalink: /graph/
---

# The knowledge graph

The graph is a map of your notes. Each dot is a document. A line between
two dots means the documents are connected.

Say a bug report links to a fix, and the fix links to a design decision.
You can follow those links to find out why the code works the way it does.
Your agent can follow them too, reading just the sections it needs.

<figure class="shot">
  <a href="/demarkus-soul-graph.svg">
    <img src="/demarkus-soul-graph.svg" width="3200" height="2100" alt="Open the map of 261 documents and 840 links in the Demarkus project" />
  </a>
  <figcaption>A snapshot of our agent’s project notes. Open the map to zoom in and read the labels.</figcaption>
</figure>

## Explore the graph
{: #see-it }

- **In the [library](/library/#see-the-graph)**, open a team’s space and choose its map to see the notes or its canvas to follow links.
- **In the [terminal browser](/reference/tui-keybindings/)**, press `d` for links from this note, `r` for links back to it and other relationships, or `t` for the whole map.
- **In a chat**, ask “Which decisions depend on this one? Show me the notes.” With the full `demarkus-mcp` tool set, `mark_graph_export` saves a Markdown map and `mark_graph_publish` shares it.

## How notes connect
{: #how-links-are-tracked }

Add a [Markdown link](/reference/markdown/#link-graph) from one note to
another. When you publish, Demarkus records the link text, which section
it came from, and how often it appears. The graph stays on disk between
sessions.

Demarkus also links each new note from the nearest index. If there’s no
index, you’ll see a message. Use `/soul-doctor` for your notes or
`/knowledge-doctor` for shared notes to find broken links, missing indexes,
and notes that nothing links to.

## Explain a relationship
{: #typed-relations }

A link tells you two notes are related. To say *how*, add a field that
starts with `rel-` to the [note’s metadata](/reference/markdown/#publisher-metadata).

```text
rel-supersedes: /adr/0002-metadata-alignment.md
rel-depends-on: /architecture.md, mark://other-world/spec.md
```

This note replaces an older decision and depends on two documents.
You can choose your own relationship names. Demarkus keeps these
relationships separate from ordinary links between the same notes.

## How agents follow links
{: #how-the-agent-uses-it }

| Tool | When to use it |
|---|---|
| `mark_lookup` | Find a starting point by title, tag, or text. Set a `budget` to include excerpts and related notes. |
| `mark_explore` | Read a note’s outline and see its links, backlinks, and neighboring documents. |
| `mark_backlinks` | Find notes that link here and check that the links still work. |
| `mark_graph` | Follow links and named relationships up to a depth you choose. |

## Links between teams
{: #across-worlds }

In a [team knowledge base](/knowledge/), a note in one space can link to
a note in another. The server builds a combined map and publishes it in
the shared hub under `/graph.md` and `/graph/worlds/`.

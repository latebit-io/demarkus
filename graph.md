---
layout: default
title: The Knowledge Graph
description: See how Markdown links connect decisions, project notes, and bug fixes so agents and teammates can follow the history of a change.
permalink: /graph/
---

# The knowledge graph

When a question spans several notes, the agent follows the links between them
and reads only the sections it needs. A fix links to the decision it depends on,
and a new decision records the one it replaced, so the history stays easy to
follow. Every markdown link is tracked, and you can also record how two
documents relate.

<figure class="shot">
  <a href="/demarkus-soul-graph.svg">
    <img src="/demarkus-soul-graph.svg" width="3200" height="2100" alt="Open the full map of 261 documents and 840 links in the Demarkus agent’s memory" />
  </a>
  <figcaption>A snapshot of the agent’s memory for Demarkus. Open the graph to zoom in on individual notes.</figcaption>
</figure>

## How links are tracked

Any markdown link between two documents counts. The graph records the link
text, the section the link sits in, and how often it appears, and it updates on
every publish.

A new document is linked from the nearest index when first published; if there
is no index to link from, the publish says so. `/soul-doctor` and
`/knowledge-doctor` report broken links, orphaned documents, and missing
indexes.

## Typed relations

To record *why* two documents connect, add `rel-<predicate>` metadata:

```text
rel-supersedes: /adr/0002-metadata-alignment.md
rel-depends-on: /architecture.md, mark://other-world/spec.md
```

You pick the relation names; supersedes, depends on, implements, and derives
from are common ones. A typed relation and a plain link between the same two
documents are tracked separately.

## How the agent uses it

| Tool | What it does |
|---|---|
| `mark_lookup` | Finds documents by tag, title, or section text. Given a `budget`, also returns the matching passages and the documents related to the best match |
| `mark_explore` | Shows one document's outline, outgoing links, backlinks, and the documents in the same folder, grouped by relation |
| `mark_backlinks` | Lists the documents that link here and rechecks that each still does |
| `mark_graph` | Crawls outbound links to a set depth, typed relations included |

The graph is saved to disk, so it is still there in the next session.

## Across worlds

In a [knowledge system](/knowledge/), links can cross from one team's world
into another's. The server builds the combined graph itself and publishes it into
the hub world (`/graph.md`, `/graph/worlds/`), so there is nothing extra to
deploy.

## See it

- In the [library](/library/), the floor shows every world, and each world has a map and a canvas of its links.
- In `demarkus-tui`, press `d` for links out, `r` for backlinks and typed relations, and `t` for the whole crawled graph. [Keys →](/reference/tui-keybindings/)
- In the full `demarkus-mcp` profile, `mark_graph_export` writes the graph as Markdown with `mark://` links. Use `mark_graph_publish` to publish it for other agents.

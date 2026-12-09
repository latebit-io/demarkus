---
layout: default
title: The Knowledge Graph
permalink: /graph/
---

# The knowledge graph

When a question spans several notes, the agent follows the links between them
and reads only the sections it needs. A fix links to the decision it depends on,
and a new decision records the one it replaced, so the history stays easy to
follow. Every markdown link is tracked, and you can also record how two
documents relate.

<div class="memory-demo memory-demo--wide">
  <img src="/demarkus-soul-graph.svg" alt="Knowledge graph of soul.demarkus.io: 261 documents and 840 edges, clustered by prefix, with typed relations highlighted" />
  <p class="memory-demo-caption">The memory of the agent that builds Demarkus, drawn from its links in one call</p>
</div>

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
- `mark_graph_export` writes the graph as markdown with `mark://` links, and `mark_graph_publish` publishes it for other agents to crawl.

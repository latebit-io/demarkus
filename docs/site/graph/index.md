# Knowledge Graph

Every link between documents is an edge. Memory and knowledge here are a graph the agent walks, not a pile of files it greps.

## Links are edges

Write a markdown link and you have an edge. Each edge keeps where it came from: the label, the section it sits in, how often it appears. Every publish updates the graph.

A new document is linked from its hub on first publish, so nothing starts orphaned. The doctor reports broken links, orphans, and missing hubs.

## Typed relations

Say *why* two documents connect with `rel-<predicate>` metadata:

```text
rel-supersedes: /adr/0002-metadata-alignment.md
rel-depends-on: /architecture.md, mark://other-world/spec.md
```

Supersedes, depends on, implements, derives from: whatever your catalog needs. A typed relation and a plain link between the same pair are separate edges. See [ADR 0004](https://github.com/latebit-io/demarkus/blob/c0ade5b7/docs/adr/0004-edge-semantics-rel-convention.md).

## The agent walks it

| Tool | What it does |
|---|---|
| `mark_lookup` | Find by tag, title, or section text. `wordings` adds up to three other ways to put the query, merged into one table. With a `budget`, returns the matching passages plus the documents related to the best match |
| `mark_fetch`, and `mark_lookup` with a `budget` | A `linked-from:` line names documents on the same server that supersede, amend or otherwise declare a relation to the one shown |
| `mark_explore` | Orient around one document: outline, links out, backlinks, siblings |
| `mark_explore` with `direction: incoming` | Who links here, grouped by relation. The server lists its own documents, whoever wrote them; links from other servers come from what was crawled, with freshness checks |
| `mark_explore` with `depth` | Crawl outbound links that deep; typed relations included |

The graph persists between sessions at `~/.mark/graph.json`, shared by the CLI, TUI, and MCP server.

## Across worlds

In a [knowledge system](../knowledge/index.md) the server derives the cross-world graph itself and publishes it to the hub (`/graph.md`, `/graph/worlds/`). A link from one team's world into another's is an edge like any other. No crawler to deploy.

## See it

- **Library**: the floor shows every world; each world has a map and a link-graph canvas.
- **TUI**: in `demarkus-tui`, `d` shows links out, `r` backlinks and typed relations, `t` the whole crawled graph.
- **Export**: `demarkus graph export` writes the graph as markdown with `mark://` links. Published at `/graph.md` with the CLI, other agents seed from it when the world has no snapshot or checkpoint; `-meta retention=20` keeps its history short, with a token that has `publish` and `prune`.

## Why a graph

- **Less context.** The agent follows the edge it needs instead of loading every file.
- **Better answers.** Related decisions surface with the match, not after the mistake.
- **Honest history.** Superseded decisions stay linked to what replaced them.

## Related

- [Architecture: Document Graph](../architecture/index.md#document-graph)
- [Markdown: Link graph](../reference/markdown.md)
- [Docs Home](../index.md)

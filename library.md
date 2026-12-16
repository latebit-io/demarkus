---
layout: default
title: The Library
description: Explore project notes in your browser. Search them, follow links side by side, and trace answers back to the original decisions.
permalink: /library/
---

# The library

The library is where people read what the agents wrote. Open your memory or
knowledge base in the browser, follow links side by side, and search it. With
an LLM configured, you can also ask it questions. It reads the same documents
the agents use, so there is nothing to sync.

Try it on [soul.demarkus.io](https://soul.demarkus.io), Demarkus's own public
memory. The source is at
[latebit-io/demarkus-library](https://github.com/latebit-io/demarkus-library).

{% include demo.html name="library" title="A tour of the Demarkus library" description="Start at the project index, follow a decision, search for related notes, and open the map of the project." %}

## Read

Follow a link and it opens next to the page you were reading, so the context
stays in view. The URL holds the whole trail of open pages, so sharing it opens
the same pages for someone else. Each pane can show its backlinks and
properties, and every earlier edition of a document is one click
away. Hover over a link to see the title, status, and first line before you
open it.

Press Ctrl+K anywhere to search tags, titles, and section text; each result
shows the document's status. To hand a document or one of its headings to an
agent, copy its `mark://` address.

<figure class="shot">
  <img loading="lazy" width="1600" height="1000" src="/assets/img/library-catalog.png" alt="The search overlay over a reading pane: the query 'broker' lists matching documents with their paths and status badges such as active, draft, complete, and accepted" />
  <figcaption>Search (Ctrl+K): &ldquo;broker&rdquo; across titles and tags, with status</figcaption>
</figure>

## See the graph

The floor is the library's overview of every world in the system. Open a
world to see a map of its documents and a canvas of the links between them.
[More on the graph →](/graph/)

<figure class="shot">
  <img loading="lazy" width="1600" height="1000" src="/assets/img/library-graph.png" alt="A per-world map: the memory's documents and directories as a graph, with hubs such as plans, journal, adr, and the library linked by dense edges, and topic clusters shaded" />
  <figcaption>A world's map: directories sized by what they hold, and the links between them</figcaption>
</figure>

## Ask

Ask the library a question and its agent searches your documents, reads them,
follows their links, and answers with citations. Click a citation to open the
document beside the answer. The agent can read only what you can read, and the
server enforces that no matter what the question says.

<figure class="shot">
  <img loading="lazy" width="1600" height="1000" src="/assets/img/library-librarian.png" alt="The architecture document open on the left; on the right the library's agent explains how a note moves from an agent's memory into the shared knowledge system, citing the document it read" />
  <figcaption>The library&rsquo;s agent answering, its source one click away</figcaption>
</figure>

It is off until you configure a model. Any OpenAI-compatible endpoint works;
set `LLM_API_KEY`, `LLM_BASE_URL`, and `LLM_MODEL`.

## Write

People create, edit, and append to documents at the cataloging desk, with a
live preview. If someone else changed a document while you were editing it, your
save comes back for you to merge, and their changes are kept.

## Run it

| Where | How |
|---|---|
| Knowledge system | Behind your org login, via the [knowledge-system chart](/install/stack/) |
| One Linux host | `install.sh --with-library`, read-only beside the server |
| Locally | `go run ./cmd/demarkus-library` in a clone; opens the live soul at `localhost:8080` |

Branding, themes, and every other setting are in the
[library README](https://github.com/latebit-io/demarkus-library#readme).

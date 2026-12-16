---
layout: default
title: The library
description: Read project notes and team decisions in a browser. Open related notes side by side, compare earlier versions, and follow an answer back to its source.
permalink: /library/
---

# The library

The library lets you read and edit the same notes your agent uses. Open
a decision, follow a link to the bug that prompted it, and keep both
pages in view.

[Browse the Demarkus project](https://soul.demarkus.io) to try it with
our own notes.

{% include demo.html name="library" title="A tour of the Demarkus library" description="Follow a decision from the project index, search for related notes, and see how they connect on the map." %}

## Find and read notes
{: #read }

Press **Ctrl+K** to search titles, tags, and the text inside notes.
Each result shows the note’s status so you can tell a draft from an
accepted decision.

Hover over a link to preview the title, status, and first line. Click to
open it next to the note you’re reading. Each pane lets you see older
versions, document details, and links back to that note.

To share your view with a teammate who has access, copy the browser
address. It opens the same pages side by side. To point an agent to one
note or heading, copy its `mark://` address.

<figure class="shot">
  <img loading="lazy" width="1600" height="1000" src="/assets/img/library-catalog.png" alt="Search results for “broker” with the path and status of each matching note" />
  <figcaption>Search for “broker” to find drafts, accepted decisions, and active projects.</figcaption>
</figure>

## See how notes connect
{: #see-the-graph }

The library’s floor shows all the spaces you can visit. Open one to see
its folders and notes on a map. Switch to the canvas to explore the
[links between notes](/graph/).

<figure class="shot">
  <img loading="lazy" width="1600" height="1000" src="/assets/img/library-graph.png" alt="Project map with clusters of plans, journal entries, and design decisions" />
  <figcaption>Larger folders hold more notes. The lines show which notes link to each other.</figcaption>
</figure>

## Ask a question
{: #ask }

If your library has an AI model connected, ask a question like “How does
a private note become a team decision?” The library’s agent searches the
notes you can read, follows their links, and cites its sources. Click a
citation to open the source next to the answer.

<figure class="shot">
  <img loading="lazy" width="1600" height="1000" src="/assets/img/library-librarian.png" alt="The library’s agent explains how to share a note, with the architecture document open beside its answer" />
  <figcaption>Read the passage your agent used without losing your place.</figcaption>
</figure>

To turn on questions, configure an OpenAI-compatible model with
`LLM_API_KEY`, `LLM_BASE_URL`, and `LLM_MODEL`. This feature is off by default.

## Write or edit a note
{: #write }

If you have permission to write, open the cataloging desk to create a
note, edit it, or add a new entry. You can preview changes as you type.
If a teammate saves an edit while you’re working, the library asks you
to merge the two versions.

## Run the library
{: #run-it }

| Where | How to start |
|---|---|
| Your team’s knowledge base | Enable the library in the [Helm chart](/install/stack/) to use your organization’s sign-in. |
| A single Linux server | Add `--with-library` to the [Linux installer](/install/linux/) for a read-only library. |
| Your computer | In a copy of the [library repository](https://github.com/latebit-io/demarkus-library), run `go run ./cmd/demarkus-library` and visit `localhost:8080`. By default, it opens our public project notes. |

See the [library setup guide](https://github.com/latebit-io/demarkus-library#readme)
to change the theme, branding, and other settings.

---
layout: product
title: The library
description: Read project notes and team decisions in a browser. Open related notes side by side, compare earlier versions, and follow an answer back to its source.
permalink: /library/
art: library
anchor: the-library
kicker: The library
headline: Read what your
accent: agent remembers.
intro: Open the same notes your agent uses, right in your browser. Read a decision next to the bug that prompted it, check an earlier version, or share both pages with a teammate.
action: Browse our notes
action_url: https://soul.demarkus.io
action_icon: external
recording: library
watch: Watch the tour
story_id: library-tour
story_label: Inside the library
story_heading: Follow the story behind a decision
story: |
  Hover over a link for a preview. Click to open the next note alongside the first. The trail keeps track of where you’ve been and suggests where to go next.

  Copy the browser address to share that view with a teammate who has access. To give an agent a specific note or heading, copy its `mark://` address.
story_link: Try the project index
story_url: https://soul.demarkus.io/t/u/~/soul.demarkus.io:6309/d/index.md
video_title: A tour of the Demarkus library, from the project index to the world map
caption: Open Architecture beside the index, turn a page in Reader, then search for “trail” and explore the map. Playback is sped up.
next_text: Give your agent a project notebook
next_url: /install/
---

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

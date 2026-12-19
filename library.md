---
layout: product
title: The library
description: Read knowledge documents side by side in your browser. Compare versions, trace a decision back to a bug report, or check the sources behind an answer.
permalink: /library/
art: library
anchor: the-library
kicker: The library
headline: Read what your
accent: agent remembers.
intro: Open the same knowledge documents your agent reads. Compare a decision with the bug report that prompted it, then send a teammate a link to both.
action: Open our library
action_url: https://soul.demarkus.io
action_icon: external
recording: library
watch: Watch the tour
story_id: library-tour
story_label: Inside the library
story_heading: Follow the story behind a decision
story: |
  Hover over a link for a preview. Click to open the document beside the one you’re reading. The trail shows how you got there and suggests where to go next.

  Copy the browser address to share that view with a teammate who has access. To give an agent a specific document or heading, copy its `mark://` address.
story_link: Try the project index
story_url: https://soul.demarkus.io/t/u/~/soul.demarkus.io:6309/d/index.md
video_title: A tour of the Demarkus library, from the project index to the world map
caption: Open Architecture beside the index, turn a page in Reader, then search for “trail” and explore the map. Playback is sped up.
next_text: Set up project memory
next_url: /install/
---

## Write or edit a knowledge document
{: #write }

If you have permission to write, open the cataloging desk to create a
document, edit it, or add a journal entry. You can preview changes as you type.
If a teammate saves an edit while you’re working, the library asks you
to merge the two versions.

## Run the library
{: #run-it }

| Where | How to start |
|---|---|
| Your team’s knowledge base | Enable the library in the [Helm chart](/install/stack/) to use your organization’s sign-in. |
| A single Linux server | Add `--with-library` to the [Linux installer](/install/linux/) for a read-only library. |
| Your computer | In a copy of the [library repository](https://github.com/latebit-io/demarkus-library), run `go run ./cmd/demarkus-library` and visit `localhost:8080`. By default, the library connects to the public Demarkus project. |

See the [library setup guide](https://github.com/latebit-io/demarkus-library#readme)
to change the theme, branding, and other settings.

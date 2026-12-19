---
layout: guide
title: Terminal keyboard shortcuts
description: Browse knowledge documents in demarkus-tui. Follow links, bookmark a page, see backlinks, and open the map.
permalink: /reference/tui-keybindings/
anchor: tui-keybindings
heading: Terminal keyboard
accent: shortcuts
section: Reference
symbol: keyboard
intro: >-
  Open a knowledge document in `demarkus-tui`. Press **Tab** to select a link, **Enter** to follow it, and **[** to go back. Try it with our public project index.
---

```bash
demarkus-tui mark://soul.demarkus.io/index.md
```
{: .copyable }

## Navigation

| Key | Action |
|-----|--------|
| `Tab` | Select the next link |
| `Enter` | Open the selected link or the address you typed |
| `[` or `Alt+Left` | Go back |
| `]` or `Alt+Right` | Go forward |
| `f` | Type an address |
| `r` | Show saved links and relationships for this document |
| `Esc` | Leave the address bar, bookmarks, or help |

## Scrolling

| Key | Action |
|-----|--------|
| `j` or `Down` | Scroll down |
| `k` or `Up` | Scroll up |
| `g` | Jump to the top |
| `G` | Jump to the bottom |

## Bookmarks

| Key | Action |
|-----|--------|
| `b` | Add or remove a bookmark for this page |
| `B` | Show all bookmarks |

## Graph view

Press **d** to see links from the current document. Select one and press
**Enter** to open it. The terminal browser and `demarkus graph` save
the [knowledge graph](/graph/) in
`~/.mark/graph.json`. When you open it again, you’ll see the saved map
while the browser checks for new links.

| Key | Action |
|-----|--------|
| `d` | Show or hide links from this document |
| `r` | Show backlinks and named relationships |
| `t` | Show the full map of known documents |
| `[` or `]` | Move to the previous or next page of relationships |
| `j` or `Down` | Select the next document |
| `k` or `Up` | Select the previous document |
| `Enter` | Open the selected document |
| `Esc` | Return to the document you were reading |
| `q` | Quit |

## General

| Key | Action |
|-----|--------|
| `?` | Show or hide help |
| `q` or `Ctrl+C` | Quit |

## Address bar

Press **f** to enter a `mark://` address.

| Key | Action |
|-----|--------|
| `Enter` | Open the address |
| `Esc` or `Tab` | Return to the current document |

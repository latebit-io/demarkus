# Site demo recordings

The site uses MP4 recordings with playback controls. Copy each
`out/demo-<name>.mp4` to `assets/video/<name>.mp4` and its poster to
`assets/video/<name>.webp`. Keep the memory, promote, and library GIFs at
`assets/img/demo-<name>.gif` for fallback links. Jekyll skips this folder.

## Terminal demos

The [VHS](https://github.com/charmbracelet/vhs) tapes for memory and
promote drive real Claude Code sessions. Pick a frame with the action
visible for each poster.

Needs `vhs`, `ffmpeg`, `python3`, `claude` signed in, the `demarkus-memory` and
`demarkus-knowledge` plugins installed, and a joined knowledge system for the
promote demo.

1. `./setup.sh payments` builds `~/demarkus-demo/payments` from `fixture/` and
   adds its hub to the local soul. Memory keeps every note, so each new
   recording of `memory-1.tape` needs a new project name.
2. `vhs memory-1.tape`: fix a double-charge bug; the agent files the decision.
3. `vhs memory-2.tape`: a fresh session recalls it before refunds work.
4. Edit `promote.tape`: the ADR path `memory-1` wrote and the target world.
   `vhs promote.tape` publishes for real.
5. `./compose.sh memory` and `./compose.sh promote` speed up the waits and
   write `out/demo-memory.gif` and `out/demo-promote.gif`. Copy them to
   `assets/img/`.
6. Clean up: archive the promoted document and the demo project in the soul.

### How the session is isolated

`env.sh` runs `claude` with only the demarkus plugins (`--plugin-dir`), their
MCP servers (`--strict-mcp-config`), and project settings. The demo repo's
`.claude/settings.local.json` pre-approves its tools and excludes
`~/.claude/CLAUDE.md`. Plugin commands loaded this way are namespaced:
`/demarkus-memory:promote`.

The memory tapes run against your local soul; `promote.tape` writes to the
knowledge system in `DEMO_KNOWLEDGE_URL` (default `https://knowledge.demarkus.io/mcp`).

## Library and Librarian

Run a release build of the Library locally with the public
[Soul of demarkus](https://soul.demarkus.io) as the only world. Keep
live updates on to show Activity. Use a fresh conversation and a configured
model for the Librarian. Keep account details and private notes off screen.

Record the browser content at 1280×800 in dark mode. Include the pointer,
trim waits, and save the two silent recordings in `out/`.

1. **`library.mkv`** — Expand the world card and open the index. Hover over
   Architecture, then open it. Switch to Reader, choose two pages, and turn
   a page. Go back to the trail, search for “trail”, open Trail URLs, then
   open Map and hover over the project index. Save the expanded world beside
   the index as `out/library.png` for the poster.
2. **`librarian.mkv`** — From the index, choose Ask. The recorded question
   was “Follow the links in /index.md to Vision and Architecture. What does
   the agent do? Cite both in one sentence.” Open Reading path while the
   Librarian works. Save the finished graph as `out/librarian.png`. Return
   to the answer, preview a source, then open both cited documents.

Run `./compose.sh library` with FFmpeg and `cwebp` installed. It makes both
MP4s, both WebP posters, and `out/demo-library.gif`. Adjust the GIF sampling
times and final delay if the tour timing changes.

Capture the stills at 1.25× device scale for 1600×1000 PNGs. Use the same
viewport and save the files under `assets/img/` at the repo root.

| File | View |
| --- | --- |
| `library-trail.png` | Project index and Architecture side by side |
| `library-catalog.png` | Search results for “trail” |
| `library-reader.png` | First two pages of Architecture in light mode |
| `library-graph.png` | World map highlighting the project index |
| `library-librarian.png` | Answer and sources beside the first cited note |

## Website illustrations and link previews

The printed atlas on the homepage lives in `_includes/atlas.html`. The
illustrations in `_includes/art/` share the planets and symbols defined in
`ink.html`. The other plates use the engraving patterns in `materials.html`.

To regenerate the halftone sun and engraved moon in `assets/atlas/`, run
`node _demos/print.cjs` with Playwright and Chrome available. The script
uses a fixed seed so the printed texture stays consistent across builds.

To refresh the ten link previews after a headline or illustration changes,
serve a local Jekyll build, then run the following command from the repository
root with Node.js, Playwright, and Chrome available. Use your local preview
address in place of the example.

```sh
node _demos/share-cards.cjs http://127.0.0.1:4000/
```

The script renders `assets/share/` from the published layouts with motion
turned off. GitHub Pages serves the files directly. It doesn’t run Playwright.

Run `node _demos/check-atlas.cjs http://127.0.0.1:4000/` against the same
local build. It checks that the header stays in place across pages, even
without web fonts, and that the section links have no gaps between click
targets. It also tests motion controls, keyboard navigation, and links
from the atlas and agent logos to their sections.

## Project graph

Run `python3 _demos/project-map.py` from the repository root to rebuild
`_data/project_map.json` from `demarkus-soul-graph.svg`. The drawing keeps
the original links and lays out the notes in groups. Repeated links count
toward the totals, even when they share a line. If the snapshot changes,
check the node numbers, colors, and link counts in the script against the
new SVG. Update `_data/landmarks.yml` and the date and totals in
`_includes/map.html` to match.

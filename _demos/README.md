# Site demo recordings

The site uses the MP4 recordings with playback controls. Keep the GIFs at
their existing URLs for fallback links. For each `memory`, `promote`, and
`library` recording, copy `out/demo-<name>.mp4` to `assets/video/<name>.mp4`
and `out/demo-<name>.gif` to `assets/img/demo-<name>.gif` at the repo root.
Pick a frame with the action visible for `assets/video/<name>.webp`.

[VHS](https://github.com/charmbracelet/vhs) tapes behind the GIFs in `assets/img/demo-*.gif`;
the library GIF is browser screenshots.
Each tape drives a real Claude Code session; nothing is mocked. Jekyll skips
this folder.

Needs `vhs`, `ffmpeg`, `python3`, `claude` signed in, the `demarkus-memory` and
`demarkus-knowledge` plugins installed, and a joined knowledge system for the
promote demo.

## Record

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

## Library walk

`demo-library.gif` is nine screenshots of [soul.demarkus.io](https://soul.demarkus.io)
in a 1710×895 viewport, saved as `out/library/01.jpg` to `09.jpg`:

1. The universe page.
2. Click the Soul of demarkus world card: its index opens.
3. Click Architecture in the index.
4. Hover the ADR 0032 link: the preview card shows.
5. Click it: Architecture and ADR 0032 side by side, the index folded to a spine.
6. `Ctrl+K`: the empty search overlay.
7. Type `near-duplicate`: the results.
8. Open "Near-duplicate detection, explained".
9. `m`: the world map.

`./compose.sh library` holds each frame for a few seconds and writes
`out/demo-library.gif`.

## How the session is isolated

`env.sh` runs `claude` with only the demarkus plugins (`--plugin-dir`), their
MCP servers (`--strict-mcp-config`), and project settings. The demo repo's
`.claude/settings.local.json` pre-approves its tools and excludes
`~/.claude/CLAUDE.md`. Plugin commands loaded this way are namespaced:
`/demarkus-memory:promote`.

The memory tapes run against your local soul; `promote.tape` writes to the
knowledge system in `DEMO_KNOWLEDGE_URL` (default `https://knowledge.demarkus.io/mcp`).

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

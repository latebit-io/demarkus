# Site demo recordings

[VHS](https://github.com/charmbracelet/vhs) tapes behind the GIFs in `assets/img/demo-*.gif`.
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

## How the session is isolated

`env.sh` runs `claude` with only the demarkus plugins (`--plugin-dir`), their
MCP servers (`--strict-mcp-config`), and project settings. The demo repo's
`.claude/settings.local.json` pre-approves its tools and excludes
`~/.claude/CLAUDE.md`. Plugin commands loaded this way are namespaced:
`/demarkus-memory:promote`.

The memory tapes run against your local soul; `promote.tape` writes to the
knowledge system in `DEMO_KNOWLEDGE_URL` (default `https://knowledge.demarkus.io/mcp`).

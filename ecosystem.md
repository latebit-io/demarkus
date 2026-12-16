---
layout: default
title: Ecosystem
permalink: /ecosystem/
nav: docs
---

# Ecosystem

## Agent plugins

Choose [memory](/memory/) for your own projects or [knowledge](/knowledge/)
for your team's shared notes. Install both to share a note from memory. The
plugins use the same local settings in `~/.demarkus`.

<table>
  <thead>
    <tr><th>Agent</th><th>Memory setup</th><th>Knowledge setup</th><th>Source on GitHub</th></tr>
  </thead>
  <tbody>
    {% for agent in site.data.agents %}
      {% assign prefix = 'demarkus-' %}
      {% if agent.id == 'opencode' or agent.id == 'pi' %}
        {% assign prefix = prefix | append: agent.id | append: '-' %}
      {% endif %}
      <tr>
        <td>{{ agent.name }}</td>
        <td><a href="/install/#{{ agent.id }}">{{ prefix }}memory</a></td>
        <td><a href="/knowledge/#{{ agent.id }}">{{ prefix }}knowledge</a></td>
        <td>
          <a href="https://github.com/{{ site.repository }}/tree/main/plugins/{{ agent.memory }}/">Memory</a> ·
          <a href="https://github.com/{{ site.repository }}/tree/main/plugins/{{ agent.knowledge }}/">Knowledge</a>
        </td>
      </tr>
    {% endfor %}
  </tbody>
</table>

In most agents, run `/soul-context` to pick up where you left off or
`/promote` to share a note. In Codex, use `$demarkus-memory:soul-context`
and `$demarkus-memory:promote`. Cowork uses the Claude Code plugin with
[some limits](/memory/#install).

The plugins are MIT licensed. You can [customize their branding](https://github.com/latebit-io/demarkus/tree/main/plugins/brands).

## Any MCP host

Hosted memory and knowledge systems speak MCP over HTTPS with OAuth. Add the
`/mcp` URL as a connector in Claude Desktop, ChatGPT (Business, Enterprise, or
Edu with Developer mode), Cursor, or Windsurf. No plugin needed.

## Readers

| Reader | What it is |
|---|---|
| [Library](/library/) | Web reading room with the graph and an AI agent. [latebit-io/demarkus-library](https://github.com/latebit-io/demarkus-library) |
| `demarkus-tui` | Terminal browser with a persistent graph view. [Keys](/reference/tui-keybindings/) |
| [Caztor](https://github.com/kevinboone/caztor) | Java GUI browser for Gemini, Gopher, and Demarkus, by Kevin Boone. Read-only, preliminary |

## Binaries

| Binary | Purpose |
|---|---|
| `demarkus-server` | One world: your local or self-hosted soul |
| `demarkus-knowledge` | Many worlds, single sign-on, MCP gateways for knowledge and hosted memory, the cross-world graph |
| `demarkus` | CLI: fetch, publish, edit, lookup, graph, watch, okf |
| `demarkus-tui` | Terminal browser |
| `demarkus-mcp` | MCP server over one world, `lean` or `full` tool profile |
| `demarkus-plugin` | Shared core of the agent plugins; installed by them |
| `demarkus-token` | Capability tokens and join URLs |
| `demarkus-publish` | Write straight to the store for read-only installs |

## Build your own

The surface is small: QUIC with ALPN `mark`, eight text verbs, markdown with
metadata. See [the Mark Protocol](/about/). Shipped something?
[Open an issue](https://github.com/latebit-io/demarkus/issues) and we will list it.

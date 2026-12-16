---
layout: guide
title: Agents and tools
description: Find the Demarkus plugins for your agent, choose how to read your notes, and see what each command-line tool does.
permalink: /ecosystem/
nav: docs
anchor: ecosystem
heading: Agents
accent: and tools
section: Getting started
symbol: tools
intro: >-
  Choose how you want to work with your notes. Use [memory](/memory/) to pick up a project in a new chat, [knowledge](/knowledge/) to search team decisions, or both to share a private note with your team.
---

## Agent plugins

Choose an agent to see its setup steps. All the plugins use the settings
in `~/.demarkus` on your computer.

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

The plugins use the MIT license. You can [customize their branding](https://github.com/latebit-io/demarkus/tree/main/plugins/brands).

## Connect without a plugin
{: #any-mcp-host }

If your agent supports remote MCP servers with OAuth, add your hosted
memory or team address ending in `/mcp` as a connector. You can do this in
Claude Desktop, Cursor, Windsurf, or ChatGPT with Developer mode on
Business, Enterprise, or Edu.

## Read your notes
{: #readers }

| Reader | What it is |
|---|---|
| [Library](/library/) | Read notes side by side in your browser, see the graph, or ask a question. [Source code](https://github.com/latebit-io/demarkus-library) |
| `demarkus-tui` | Browse notes and their links in your terminal. [Keyboard shortcuts](/reference/tui-keybindings/) |
| [Caztor](https://github.com/kevinboone/caztor) | Kevin Boone’s Java browser for Gemini, Gopher, and Demarkus. Demarkus support is experimental and read-only. |

## Command-line tools and servers
{: #binaries }

| Binary | Purpose |
|---|---|
| `demarkus-server` | Serve one collection of notes locally or on your own server |
| `demarkus-knowledge` | Host multiple team spaces, single sign-on, agent access, and the shared graph |
| `demarkus` | Read, edit, search, map, watch, import, and export notes |
| `demarkus-tui` | Browse notes in a terminal |
| `demarkus-mcp` | Connect an agent to one space with the `lean` or `full` set of MCP tools |
| `demarkus-plugin` | Run the helper that the agent plugins install automatically |
| `demarkus-token` | Generate access tokens and join URLs |
| `demarkus-publish` | Publish directly on a server that accepts only read requests |

## Build your own

[The Mark Protocol](/about/) uses eight text commands over QUIC with
ALPN `mark`. If you’ve built a compatible tool, [tell us about it on
GitHub](https://github.com/latebit-io/demarkus/issues) so we can add it here.

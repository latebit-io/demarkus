---
layout: default
title: Install
description: Install Demarkus for Claude Code, Codex, Cursor, OpenCode, Antigravity, pi, or Cowork. Test recall and connect your team's knowledge base.
permalink: /install/
redirect_from:
  - /setup/
---

# Install

Choose the memory plugin for your own projects. Add the knowledge plugin when
you want to search your team’s notes or share one of yours.

## Memory for your agent

Choose your agent below. The plugins share a local memory under
`~/.demarkus`, so you can switch agents on the same machine. Use macOS,
Linux, or [WSL2 on Windows](/install/windows/).

{% include quick-start.html %}

### Try it in two sessions

1. In a test project, tell your agent “Remember that we use UTC for every timestamp in the activity log.”
2. Start a fresh session in the same project and ask “Which time zone should the activity log use?”
3. Ask to see the note. You should see the decision about UTC and where your agent saved it.

[See how memory works](/memory/) · [Connect a different MCP agent](/memory/#any-mcp-agent)

## Join a knowledge base

[Install the knowledge plugin for your agent](/knowledge/#join){: data-agent-link="true"}, enter the
address your team gave you, and sign in. You can also try the public system
at `https://knowledge.demarkus.io`.

## Run a knowledge system

To run your team's knowledge base on Kubernetes, [prepare a Helm values file](/install/stack/).
It configures team spaces, single sign-on, MCP access, and the [library](/library/).

```bash
helm upgrade --install demarkus oci://ghcr.io/latebit-io/charts/demarkus-knowledge-system \
  --namespace demarkus --create-namespace --values knowledge-system.yaml
```
{: .copyable }

## Binaries

For a manual install, choose one of the following commands.

**Client only on macOS or Linux** includes the CLI, terminal browser, and MCP server.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | bash -s -- --client-only
```
{: .copyable }

**Server and client on macOS**

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | bash
```
{: .copyable }

**Server and client on Linux**

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | sudo bash
```
{: .copyable }

| Platform | Guide |
|---|---|
| macOS | [launchd service, TLS, build from source](/install/macos/) |
| Linux | [systemd, Let's Encrypt, read-only chroot, reading room](/install/linux/) |
| Windows | [inside WSL2](/install/windows/) |
| Docker | [multi-arch image, compose, TLS](/install/docker/) |

[Upgrade & uninstall](/upgrade/) · [Troubleshooting](/troubleshooting/) · [Self-hosting guides](/scenarios/)

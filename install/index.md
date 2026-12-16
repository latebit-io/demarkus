---
layout: default
title: Installation
description: Install Demarkus for Claude Code, Codex, Cursor, OpenCode, Antigravity, pi, or Cowork. Test recall and connect your team's knowledge base.
permalink: /install/
redirect_from:
  - /setup/
---

# Install Demarkus
{: #install }

To give your agent a project notebook, install the memory plugin. It sets
up local storage for you. Add the [knowledge plugin](#join-a-knowledge-base)
when you want to search or share team notes.

## Memory for your agent

Choose your agent below. On macOS, Linux, or [Windows with WSL2](/install/windows/),
all the plugins on your computer share the notes in `~/.demarkus`.

{% include quick-start.html %}

### Try it in two chats
{: #try-it-in-two-sessions }

1. In a test project, tell your agent “Remember that we use UTC for timestamps.”
2. Open a new chat in the same project and ask “Which time zone do we use?”
3. Your agent should answer “UTC.” Ask it to show you the note so you can see where it saved the decision.

[See how memory works](/memory/) · [Connect an agent without a plugin](/memory/#any-mcp-agent)

## Join a knowledge base

[Install the knowledge plugin for your agent](/knowledge/#join){: data-agent-link="true"}
and enter the address your team gave you. To try it first, use our public
knowledge base at `https://knowledge.demarkus.io`.

## Host a team knowledge base
{: #run-a-knowledge-system }

If you manage your team’s Kubernetes cluster, [prepare a Helm values
file](/install/stack/) with your team spaces, sign-in settings, and access
for agents. You can also enable the [library](/library/). Then run the
install command.

```bash
helm upgrade --install demarkus oci://ghcr.io/latebit-io/charts/demarkus-knowledge-system \
  --namespace demarkus --create-namespace --values knowledge-system.yaml
```
{: .copyable }

## Install the command-line tools or server
{: #binaries }

You can skip this section if you only need the plugins. To work in a
terminal or host Demarkus yourself, choose one of the commands below.

**Client tools for macOS or Linux** include the command-line client, the
terminal browser, and the MCP server.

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
| macOS | [Run at login, configure TLS, or build from source](/install/macos/) |
| Linux | [Set up systemd, certificates, or a read-only library](/install/linux/) |
| Windows | [Install in WSL2](/install/windows/) |
| Docker | [Use Docker Compose and TLS](/install/docker/) |

[Update or uninstall](/upgrade/) · [Troubleshooting](/troubleshooting/) · [Self-hosting guides](/scenarios/)

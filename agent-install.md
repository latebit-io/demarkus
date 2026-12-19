---
layout: guide
title: Ask your agent to set up a server
description: Give your AI agent the details it needs to install a Demarkus server and check that it works.
permalink: /agent-install/
nav: docs
anchor: agent-install
heading: Ask your agent to
accent: set up a server
section: Installation
symbol: robot
intro: >-
  Tell your agent where to store your knowledge documents, who can read them, and how to check the server. For local project memory, [install the memory plugin](/install/#memory-for-your-agent).
---

## What to tell your agent
{: #tell-it }

- Which operating system you use and where to store your documents
- Whether only this computer, your team, or the public should have access
- Which domain and certificates to use if other computers will connect
- Whether you want to add an MCP connection for your agent

## Copy this request
{: #brief-to-paste }

Add your choices to this request and paste it into your agent’s chat.

```text
Help me install and configure a Demarkus server on this computer.
Ask me about any missing setup details before changing anything.

1. Check for an existing installation and preserve my knowledge documents and settings.
2. Use the official installer at
   https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh
   Run it with bash on macOS or sudo bash on Linux.
   For Let's Encrypt, use --domain <domain> --root <content-directory>.
   For my own certificate, use --tls-cert <cert.pem> --tls-key <key.pem>.
   On Linux, add --with-library if I ask for a read-only web library.
3. Limit access to the audience I chose. For local use, bind the
   service to 127.0.0.1. Confirm who can read and publish documents.
4. Check the service and test /health with the demarkus client.
   Use --insecure only for a local test with a self-signed certificate.
5. If I ask for MCP, configure demarkus-mcp and check mark_list.
   Keep tokens out of the chat and any files under version control.
6. Tell me what you installed, where the files are, and how to start
   and stop the service. Show me the result of the health check.
```
{: .copyable }

## Check the result
{: #check }

For a local server with the default self-signed certificate, open a
terminal on the same computer and run this check.

```bash
demarkus --insecure mark://127.0.0.1:6309/health
```

For a server with a trusted certificate, use its hostname and leave out
`--insecure`. If you connected MCP, ask your agent to list the documents with
`mark_list`. An empty list is normal on a new server.

[macOS](/install/macos/) · [Linux](/install/linux/) · [Windows](/install/windows/) · [Docker](/install/docker/)

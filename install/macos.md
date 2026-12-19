---
layout: guide
title: Install on macOS
description: Install the Demarkus command-line tools on a Mac, start a server at login, or build from source.
permalink: /install/macos/
anchor: install-on-macos
heading: Install on
accent: macOS
symbol: laptop
intro: >-
  Use Terminal to read and write knowledge documents or run your own server on a Mac. For local agent memory, [install the plugin](/install/#memory-for-your-agent). It handles the setup for you.
---

## Install the client tools
{: #client-only-recommended-first-step }

This command installs the command-line client, terminal browser, and MCP server.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | bash -s -- --client-only
```

The installer tries `/usr/local/bin` first. If it uses `~/.local/bin`, add
that folder to your shell’s `PATH`. For zsh, run these two lines.

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
```

Check that each tool prints its help.

```bash
demarkus --help
demarkus-tui --help
demarkus-mcp --help
```

## Install the server and client
{: #server--client-full-install }

Choose one of these commands to run the server when you log in.
The service listens on all network interfaces by default, and reads
are open unless you [restrict access](/security/#authentication).
To keep your project memory on this Mac, [use the memory plugin](/install/)
or [run a server on the loopback address](#running-manually-without-launchd).

### With your own TLS certificate

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | \
  bash -s -- --tls-cert /path/to/cert.pem --tls-key /path/to/key.pem
```

### With a self-signed certificate
{: #with-self-signed-tls-devlocal }

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | bash
```

Use this option on a test network. If you connect from the same Mac,
add `--insecure` to the client command for the self-signed certificate.

### What the installer does

- Downloads binaries for `darwin/arm64` or `darwin/amd64` from GitHub Releases
- Verifies checksums before installing
- Creates a launchd plist at `~/Library/LaunchAgents/io.latebit.demarkus.plist`
- Starts the server automatically on login
- Copies TLS certificates to `~/.demarkus/tls/` if provided

## Run the server in Terminal
{: #running-manually-without-launchd }

To run a local server by hand, choose a folder for your documents. If the
login service is already running, use a different port, such as `-port 6310`.

```bash
demarkus-server -root ~/my-docs -listen 127.0.0.1
```

To use your own certificate, include the paths to both files.

```bash
demarkus-server -root ~/my-docs -listen 127.0.0.1 -tls-cert ~/cert.pem -tls-key ~/key.pem
```

## Build from source

Install Go 1.27 or later and run the build from the repository root.

```bash
git clone https://github.com/latebit-io/demarkus.git
cd demarkus
make all
```

The build puts the tools in `server/bin/`, `client/bin/`, `tools/bin/`,
and `knowledge/bin/`.

## Upgrade

```bash
demarkus-install update
```

You can also run the installer again. It keeps your tokens, certificates, and documents.

## Uninstall

[Check what the uninstaller removes](/upgrade/#uninstall) before you run it.

```bash
demarkus-install uninstall
```

## Related

- [Set up a personal wiki](/scenarios/personal-wiki/)
- [Troubleshooting](/troubleshooting/)

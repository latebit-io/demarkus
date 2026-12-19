---
layout: guide
title: Troubleshooting
description: Fix missing memory tools, sign-in problems, installation errors, failed connections, and knowledge documents that won’t save.
permalink: /troubleshooting/
nav: docs
anchor: troubleshooting
heading: Troubleshooting
accent: Demarkus
section: Maintenance
symbol: magnifier
intro: >-
  Can’t find a decision from an earlier session? Run `/soul-status` or, in Codex, `$demarkus-memory:soul-status`. You’ll see which memory your project uses and what to check next.
---

## Agent plugins
{: #plugin-issues }

### Memory tools are missing
{: #memory-tools-missing-or-failing }

Start a new chat in the project after you install the plugin. If you
still can’t see the tools, check your agent’s settings.

- In **Cursor**, open **Settings → MCP**. If `demarkus-memory` shows a failure before your first chat, turn it off and back on once.
- In **OpenCode**, restart the app. The first session sets up your memory.
- In **pi** with the older MCP adapter, run `/mcp` or restart to connect.
- In **Codex**, [review the Demarkus hooks](#codex-hooks) and [finish setup](/install/#codex) in a fresh thread.

Use `/soul-init` if you need to set up local memory again.

### Codex asks you to approve hooks
{: #codex-hooks }

After a plugin update, restart the Codex CLI. An open session can still show
the previous hooks as active.

1. Choose **Review hooks** at startup or enter `/hooks`.
2. Select an event with a **Review** count and press `Enter`.
3. Read the Demarkus command. Press `t` to trust that hook, then repeat for the others. Press `Esc` to return to the event list.

On the event list, `t` trusts **all** pending hooks. If there’s no **Review**
column after restarting, the session has no hooks waiting for approval.

### You can’t connect to a knowledge base
{: #knowledge-system-wont-connect }

Check the full address, including `https://`, and follow the
[join steps for your agent](/knowledge/#join).

- **Cursor** and **OpenCode V2** need a restart after you join. Sign in under **Settings → MCP** in Cursor. In OpenCode, select the server in `/mcps` and sign in.
- In **Codex**, join with `$demarkus-knowledge:knowledge-join <url>`. If sign-in is pending, run `codex mcp list` in a terminal to find the server name, then run `codex mcp login <slug>` with that name. Restart Codex and open a new thread.

### A knowledge document won’t save
{: #a-write-is-refused }

The error message identifies the check that stopped the save.

| Message | What to do |
|---|---|
| Missing tags or required fields | Add the values your team’s [policy](/knowledge/#policy) requires to `metadata`. |
| Secret detected | Remove the secret from the line the message identifies. |
| Near-duplicate | Update the existing document. If both are useful, pass `near-duplicate-override` with a reason. |
| Wrong destination | Run `/soul-default` to choose where your agent saves project memory. |

## Installation
{: #install-issues }

### `Permission denied` writing to `/usr/local/bin`

For a client install, the installer tries `sudo` if it can’t write to
`/usr/local/bin`. On a fresh install without `sudo`, it can use
`~/.local/bin`. Check the install location in the output. On Linux, a
[server install](/install/linux/) needs permission to set up systemd.

### `command not found: demarkus`

Check that your shell looks in the folder where the installer put the
tools. If it used `~/.local/bin`, check your `PATH`.

```bash
echo "$PATH" | tr ':' '\n' | grep -Fx "$HOME/.local/bin"
```

If that prints nothing and you use zsh, add the folder and reload your
shell settings.

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
```

### Checksum mismatch

The downloaded file doesn’t match the release checksum. Run your
[install command](/install/#binaries) again to download a fresh copy.
If the error continues, [report it](https://github.com/latebit-io/demarkus/issues)
with the release and platform.

## Connections
{: #connection-issues }

### `x509: certificate signed by unknown authority`

Your client couldn’t verify the server’s certificate. On a remote server,
check the certificate and its chain. For a local test using the built-in
self-signed certificate, check the connection with `--insecure`.

```bash
demarkus --insecure mark://localhost:6309/health
```

### `connection refused` or timeout

Check the server address and port. Then check whether the service is
running and read the recent logs.

**macOS with launchd**

```bash
launchctl list | grep demarkus
tail -f ~/.demarkus/logs/demarkus.err
```

**Linux with systemd**

```bash
sudo systemctl status demarkus
journalctl -u demarkus -f
```

If you normally start the server by hand, use your content directory in
place of `~/my-docs`.

```bash
demarkus-server -root ~/my-docs -listen 127.0.0.1
```

### You can’t connect from another computer
{: #cant-connect-from-another-machine }

If the server is meant to accept remote connections, check its listening
address and firewall rules. On Linux, look for a UDP listener on port 6309.

```bash
ss -ulnp | grep 6309
```

A server bound to `127.0.0.1` accepts only local connections. For a
public server, check the [network setup](/scenarios/public-hub/#set-up).

## Server
{: #server-issues }

### `No such file or directory` on startup

Check the path you passed to `-root`. If this is a new server and the
directory doesn’t exist, create it and give the service user access.
For example, if you run the server yourself, you can use a folder in
your home directory.

```bash
mkdir -p ~/my-docs
demarkus-publish -root ~/my-docs -path /index.md -body "# Hello"
```

### Saving returns `unauthorized` or `forbidden`
{: #writes-returning-unauthorized-or-forbidden }

1. Check that the server reads the right token file with `-tokens /path/to/tokens.toml`.
2. Make sure the token grants `publish` on the path you’re editing.
3. Use the raw token that `demarkus-token generate` printed. The token label only identifies it in the logs.

### The service won’t start with `launchctl load` on macOS 14 or later
{: #server-wont-start-after-launchctl-load-macos-14 }

Use `launchctl bootstrap` to load the service for your user account.

```bash
launchctl bootstrap "gui/$(id -u)" ~/Library/LaunchAgents/io.latebit.demarkus.plist
```

## Terminal browser
{: #tui-issues }

### The browser opens to a blank screen
{: #tui-shows-blank-screen }

Include a document path in the address. For a local server with an
index and a self-signed certificate, try this command.

```bash
demarkus-tui --insecure mark://localhost:6309/index.md
```

### A link won’t open
{: #links-dont-navigate }

Press **Tab** until the link is highlighted, then press **Enter**.
[See all keyboard shortcuts](/reference/tui-keybindings/).

## MCP connections
{: #mcp-issues }

### `demarkus-mcp` not found

The [client installer](/install/#binaries) includes `demarkus-mcp` alongside
`demarkus` and `demarkus-tui`. Check your `PATH` and reinstall the client
tools if the file is missing.

### MCP tools are missing in Claude Code
{: #mcp-tools-not-appearing-in-claude-code }

For a manual setup, put `.mcp.json` in the project’s top folder and use
the full path to `demarkus-mcp` in the `command` field. This command prints
the path.

```bash
command -v demarkus-mcp
```

### `mark_publish` returns `conflict`

The document changed after you opened it. Review the suggested merge or fetch
the latest version and apply your edits to it. Try again with that
version number as `expected_version`.

## Get help
{: #getting-help }

[Open a GitHub issue](https://github.com/latebit-io/demarkus/issues) with
your platform, version, and the steps that led to the error. Remove any
tokens and private content before sharing logs. You can also search
[our project history](https://soul.demarkus.io) for previous fixes.

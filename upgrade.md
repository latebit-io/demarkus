---
layout: guide
title: Update or uninstall
description: Update an agent plugin, server, or terminal tool. Check the installed version and see what the uninstaller removes before you run it.
permalink: /upgrade/
nav: docs
anchor: upgrade--uninstall
heading: Update or uninstall
accent: Demarkus
section: Maintenance
symbol: refresh
intro: >-
  Follow the steps for the way you installed Demarkus. If you only installed a plugin, you can skip the instructions for the server and command-line tools.
---

## Agent plugins
{: #plugins }

Plugin updates preserve your knowledge documents. If you use both Memory
and Knowledge, update both plugins. Start a new session when you’re done.

| Agent | How to update |
|---|---|
| Claude Code or Cowork | Refresh the Demarkus marketplace and update the plugin in your plugin manager. |
| Codex | Run `codex plugin marketplace upgrade demarkus` once for all installed Demarkus plugins. Restart Codex and [review changed hooks](/troubleshooting/#codex-hooks) if prompted. |
| Cursor | Choose **Refresh** in marketplace settings. Restart Cursor if the connection settings changed. |
| OpenCode | Run `opencode plugin check` and follow the [package update steps](https://github.com/latebit-io/demarkus/tree/main/plugins/opencode-memory/#update). |
| Antigravity | For each plugin you use, rerun the `agy plugin install` command from the [Memory](/install/#antigravity) or [Knowledge](/knowledge/#antigravity) guide. |
| pi | [Update the package](https://github.com/latebit-io/demarkus/tree/main/plugins/pi-memory/#update) using the same source you installed it from. |

If you registered a **local checkout** as your Codex marketplace, pull the
changes there instead. Rerun only the `codex plugin add` line for each
installed plugin ([Memory](https://github.com/latebit-io/demarkus/tree/main/plugins/codex-memory/#install),
[Knowledge](https://github.com/latebit-io/demarkus/tree/main/plugins/codex-knowledge/#install)),
then restart Codex.

## Team knowledge bases
{: #knowledge-systems }

Update your [Helm release](/install/stack/) or change the version in
your GitOps configuration.

## Server and client tools
{: #binaries }

### Use the update helper
{: #using-demarkus-install-recommended }

If you ran the install script, use the command for your system.
On macOS, run the helper as your usual user.

```bash
demarkus-install update
```

For a Linux server installed system-wide, run it with `sudo`.

```bash
sudo demarkus-install update
```

The helper downloads the latest releases, checks the files against their
checksums, replaces the installed tools, and restarts the service.

### Run the installer again
{: #re-running-the-install-script }

You can also repeat your original [installation command](/install/#binaries).
Use the same options to keep the service configuration. For example,
to update just the client tools on macOS or Linux, run this command.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | bash -s -- --client-only
```

## What gets updated

- The server, `demarkus-token`, and `demarkus-publish` on server installations
- The command-line client, terminal browser, and MCP server
- The library if you installed it with `--with-library`
- The `demarkus-install` helper itself

## What stays in place
{: #what-is-preserved }

Updates preserve your documents, tokens, and TLS certificates. The installer
only rewrites the service configuration if you change its options.

| Files | Linux | macOS |
|---|---|---|
| Tokens | `/etc/demarkus/tokens.toml` | `~/.demarkus/tokens.toml` |
| TLS certificates | `/etc/demarkus/tls/` | `~/.demarkus/tls/` |
| Default content directory | `/var/lib/demarkus` | `~/.demarkus/content` |

## Check your version
{: #check-installed-version }

Run `demarkus-server -version` or `demarkus-mcp -version` to see which
release you have. The installer also records the version in
`/etc/demarkus/version` on Linux or `~/.demarkus/version` on macOS.
The update helper reads that file to compare your version with the latest release.

## Uninstall

**Before you uninstall**, save any tokens or certificates you’ll need later.
The helper removes the tools, service, and installer configuration, including
tokens and TLS certificates. It asks before removing your knowledge documents.
Add `--keep-data` to keep them without a prompt.

**On macOS**, if you installed before October 23, 2026, run
`demarkus-install update` first. The current helper leaves your plugins and
project memory in `~/.demarkus` intact.

```bash
demarkus-install uninstall
```

**On Linux**, the uninstaller removes the entire `/etc/demarkus` directory.

```bash
sudo demarkus-install uninstall
```

## Related

- [Install on macOS](/install/macos/)
- [Install on Linux](/install/linux/)
- [Troubleshooting](/troubleshooting/)

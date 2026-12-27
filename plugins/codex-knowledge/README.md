# Demarkus Knowledge for Codex

Consult a shared catalog, check its health and promote reviewed notes. This plugin works independently of [Memory](../codex-memory/). It uses the shared Demarkus registry and starts no local server.

## Install

Run these commands in a terminal on macOS or Linux. Skip the first command if you already added the Demarkus marketplace for Memory.

```bash
codex plugin marketplace add latebit-io/demarkus
codex plugin add demarkus-knowledge@demarkus
```

Open `/hooks` in Codex and review the Demarkus hooks. Once you trust them, start a new thread. The session hook installs the shared helper and loads guidance for joined systems. Codex uses Git for the marketplace. Setup uses Bash, curl, tar, install and either sha256sum or shasum.

Trusted hooks provide recall reminders and write checks. An `ask` verdict blocks the write because Codex cannot prompt for that hook decision. The broker enforces its own publishing policy.

## Connect a broker

In Codex, supply your organization's broker base URL.

```text
$demarkus-knowledge:knowledge-join https://knowledge.example.com
```

This validates the broker and registers its HTTP MCP endpoint. An existing Demarkus registration from another harness can be reused. Codex manages OAuth credentials. Complete browser sign-in, then restart Codex. If the endpoint is registered and sign-in is pending, run `codex mcp login '<slug>'` in a terminal. Use the slug shown by `codex mcp list`.

Run `$demarkus-knowledge:knowledge` to list joined systems and inspect their hubs. `$demarkus-knowledge:knowledge-doctor` audits the catalog. `$demarkus-knowledge:knowledge-promote` checks a staged draft and requires approval before publication. `$demarkus-knowledge:knowledge-drift` reports documents this repository's commits have outdated.

Start a new thread after adding or changing an endpoint. The write hook checks its address against the session's original registration. Removing the Codex endpoint keeps the broker registered for other harnesses. Request retirement separately once all clients have disconnected to remove the shared write policy.

A second `PreToolUse` hook refuses a listed live source once per turn until the knowledge system has been read. It is off until you list sources in `~/.demarkus/plugin-knowledge.consult-first`: [Consult-first check](../claude-code-knowledge/README.md#consult-first-check). Trust the new entry in `/hooks` after an update.

## Update

Run this once to update all installed Demarkus plugins.

```bash
codex plugin marketplace upgrade demarkus
```

If you registered a **local checkout**, pull the changes there instead. Rerun only the `codex plugin add` line for each installed plugin ([Memory](../codex-memory/#install), [Knowledge](#install)).

Restart Codex before resuming your thread. If prompted, choose **Review hooks**. Select an event with a **Review** count and press `Enter`. Check each Demarkus command, then press `t` to trust that hook. On the event list, `t` trusts **all** pending hooks.

For local builds and tests, see [Development](../codex-memory/#development). Edit prompts in [prompt-source](../prompt-source/).

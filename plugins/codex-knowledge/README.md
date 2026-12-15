# Demarkus Knowledge for Codex

Consult a shared catalog, check its health and promote reviewed notes. This plugin works independently of [Memory](../codex-memory/). It uses the shared Demarkus registry and starts no local server.

## Install

Use the Codex CLI on macOS or Linux with Bash, curl, tar, install and either sha256sum or shasum. This checkout needs Go for the first build. From the repository root, skip the build and marketplace commands if you already ran them for Memory.

```bash
bash scripts/build-codex-helper.sh
codex plugin marketplace add "$PWD"
codex plugin add demarkus-knowledge@demarkus
```

In Codex, open `/hooks`, review and trust the Demarkus hooks and start a new session. Session start installs the shared helper and loads guidance for joined systems. Trusted hooks provide recall reminders and write checks. An `ask` verdict blocks the write because Codex cannot prompt for that hook decision. The broker enforces its own publishing policy.

## Connect a broker

In Codex, supply your organization's broker base URL.

```text
$demarkus-knowledge:knowledge-join https://knowledge.example.com
```

This validates the broker and registers its HTTP MCP endpoint. An existing Demarkus registration from another harness can be reused. Codex manages OAuth credentials. Complete browser sign-in, then restart Codex. If the endpoint is registered and sign-in is pending, run `codex mcp login '<slug>'` in a terminal. Use the slug shown by `codex mcp list`.

Run `$demarkus-knowledge:knowledge` to list joined systems and inspect their hubs. `$demarkus-knowledge:knowledge-doctor` audits the catalog. `$demarkus-knowledge:knowledge-promote` checks a staged draft and requires approval before publication.

Start a new thread after adding or changing an endpoint. The write hook checks its address against the session's original registration. Removing the Codex endpoint keeps the broker registered for other harnesses. Request retirement separately once all clients have disconnected to remove the shared write policy.

A second `PreToolUse` hook refuses a listed live source once per turn until the knowledge system has been read. It is off until you list sources in `~/.demarkus/plugin-knowledge.consult-first`: [Consult-first check](../claude-code-knowledge/README.md#consult-first-check). Trust the new entry in `/hooks` after an update.

The build installs `~/.demarkus/bin/demarkus-plugin-codex` for hooks and endpoint checks. A hook runs this build when the shared helper is missing, predates Codex, or cannot confirm that hook and this build can. After updating the checkout, rebuild the helper, rerun `codex plugin add demarkus-knowledge@demarkus`, review changed hooks and restart Codex. Edit prompts in [prompt-source](../prompt-source/).

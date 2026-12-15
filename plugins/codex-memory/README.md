# Demarkus Memory for Codex

Use a local or remote soul for project decisions, context and journals. Codex shares the binaries, project bindings, tokens and store under `~/.demarkus` with the other Demarkus plugins.

## Install

Use the Codex CLI on macOS or Linux with Bash, curl, tar, install and either sha256sum or shasum. Tested with Codex CLI 0.177.4. This checkout needs Go for the first build. Run these commands from the repository root.

```bash
bash scripts/build-codex-helper.sh
codex plugin marketplace add "$PWD"
bash plugins/codex-memory/scripts/install.sh
```

The installer downloads the shared helper and provisions local memory before enabling the plugin. This keeps downloads outside the MCP startup timeout. If setup fails, fix the reported error and rerun the installer. Start Codex, open `/hooks`, review and trust the Demarkus hooks, then start a new session. Run `$demarkus-memory:soul-status` to verify setup.

The build installs `~/.demarkus/bin/demarkus-plugin-codex` for hooks and endpoint checks. A hook runs this build when the shared helper is missing, predates Codex, or cannot confirm that hook and this build can. The bundled `demarkus-memory` MCP server runs the shared helper with `mcp-serve`. It reads credentials from the Demarkus configuration.

For a manual installation, back up `~/.codex/config.toml` first. Remove the old Demarkus hooks, their trust records and the duplicate server. Preserve unrelated settings even inside the old installer markers.

## Use

- `$demarkus-memory:soul-context` restores project context. Use `$demarkus-memory:soul-journal` with an entry or let it summarize the session.
- `$demarkus-memory:soul-join` connects a new QUIC or HTTPS soul. `$demarkus-memory:soul-default` selects a joined soul for this repository.
- `$demarkus-memory:promote-scan` lists candidates. `$demarkus-memory:promote <path>` stages a document for review through [Knowledge](../codex-knowledge/).

A remote soul already joined in another harness needs its own Codex MCP entry. Check `codex mcp list` for name conflicts first. For a direct QUIC soul replace `<slug>` with its existing catalog name and run

```bash
codex mcp add '<slug>' -- "$HOME/.demarkus/bin/demarkus-plugin" mcp-serve --memory '<slug>'
```

For a hosted soul use `codex mcp add '<slug>' --url '<broker-url>/mcp'` and complete OAuth. Restart Codex and start a new thread. A missing bound server prevents project writes. Preserve the binding until you intend to change it.

Codex records the verified remote names and address fingerprints at session start. The write hook checks the current catalog and Codex configuration against that record. Changing or reusing a name requires a new thread. Session records under `~/.demarkus/codex-sessions` expire after seven days. The hook cannot inspect a live socket or tell which OAuth account a broker is using.

## Hooks

Session start provisions the helper and injects project guidance. A recall question triggers a lookup reminder. The shared helper checks writes, reports warnings and suggests promotion for new ADRs. Codex currently cannot enforce a hook's `ask` decision, so the adapter denies that write. Fix the flagged input before retrying. Untrusted hooks do not run.

A session's first tool call is refused once when the soul has not been read yet; `DEMARKUS_RECALL_FIRST=off` turns that off. Rules and limits: [Recall-first check](../claude-code/README.md#recall-first-check). It is a second `PreToolUse` entry: after an update Codex asks you to trust it in `/hooks`, and it does not run until you do.

The helper reads completed Codex events directly from the transcript for untrusted-read checks and the journal reminder. A missing transcript limits these checks. Edits made solely through shell commands may not trigger a reminder. The Stop hook can request one follow-up per session.

After updating the checkout, rebuild the helper, rerun `bash plugins/codex-memory/scripts/install.sh`, review changed hooks and restart Codex. Edit prompts in [prompt-source](../prompt-source/). Run `bash scripts/test-codex-plugins.sh` from the repository root to test both plugins. The test uses jq.

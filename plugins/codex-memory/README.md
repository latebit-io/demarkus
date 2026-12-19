# Demarkus Memory for Codex

Use a local or remote soul for project decisions, context and journals. Codex shares the binaries, project bindings, tokens and store under `~/.demarkus` with the other Demarkus plugins.

## Install

Run these commands in a terminal on macOS or Linux. Skip the first command if you already added the Demarkus marketplace for Knowledge.

```bash
codex plugin marketplace add latebit-io/demarkus
codex plugin add demarkus-memory@demarkus
```

Open `/hooks` in Codex and review the Demarkus hooks. Once you trust them, start a new thread and run `$demarkus-memory:soul-status` to check the connection.

The first launch downloads the helper, verifies its checksum and sets up local memory. It can take a few minutes. Codex uses Git for the marketplace. Setup uses Bash, curl, tar, install and either sha256sum or shasum. If setup fails, check the startup error, fix the cause and restart Codex to retry.

If you previously configured Demarkus by hand, back up `~/.codex/config.toml` before removing duplicate Demarkus hooks, trust records and server entries. Keep unrelated settings.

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

## Update

Run this once to update all installed Demarkus plugins.

```bash
codex plugin marketplace upgrade demarkus
```

If you registered a **local checkout**, pull the changes there instead. Rerun only the `codex plugin add` line for each installed plugin ([Memory](#install), [Knowledge](../codex-knowledge/#install)).

Restart Codex before resuming your thread. If prompted, choose **Review hooks**. Select an event with a **Review** count and press `Enter`. Check each Demarkus command, then press `t` to trust that hook. On the event list, `t` trusts **all** pending hooks.

## Development

To test a checkout, run `codex plugin marketplace add "$PWD"` from its root in a separate Codex profile. For unreleased hook support, `bash scripts/build-codex-helper.sh` builds a Go fallback at `~/.demarkus/bin/demarkus-plugin-codex`. Run `bash scripts/test-codex-plugins.sh` to test both plugins with Go and jq. Edit prompts in [prompt-source](../prompt-source/).

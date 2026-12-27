# Demarkus plugins

[Install Memory](https://www.demarkus.io/install/) or [connect to Knowledge](https://www.demarkus.io/knowledge/#join).

## Where to change behavior

[demarkus-plugin](../tools/demarkus-plugin/) owns setup, guidance, consent, write checks, untrusted read detection and reminders. Add a policy or change a decision there. Test it against the host payloads it needs to support.

Each marketplace distributes one plugin directory. Every bundle includes its own copy of the files it needs. Edit the source listed below and sync the copies.

| Responsibility | Source |
| --- | --- |
| Download and verify the first helper | [bootstrap.sh](claude-code/scripts/bootstrap.sh) |
| Launch MCP, handle missing helpers and enforce hook deadlines | [run.sh](claude-code/hooks/run.sh) |
| Select a compatible Codex helper and check existing endpoints | [codex.sh](codex-memory/scripts/codex.sh) |
| Send pi and OpenCode calls to the helper | [runtime.ts](opencode-memory/src/runtime.ts) |
| Map pi events, register commands and connect MCP | [plugin.ts](pi-memory/src/plugin.ts), [native.ts](pi-memory/src/native.ts) |
| Map OpenCode events, approvals and session lifetimes | [opencode.ts](opencode-memory/src/opencode.ts), [host-ask.ts](opencode-memory/src/host-ask.ts), [sessions.ts](opencode-memory/src/sessions.ts) |
| Register OpenCode commands and skills | [package.ts](opencode-memory/src/package.ts) |
| Edit prompts and branded packages | [prompt-source](prompt-source/) |

## Editing MCP configuration

Finish saving changes in your editor before running setup. Demarkus serializes its own updates. It checks the file contents, permissions and symlink target immediately before replacing or deleting a file, including during rollback. On a conflict it leaves that file alone and reports the error. Inspect the current configuration before retrying.

Editors do not share the helper's lock. A save between the final check and the filesystem operation can still be lost. Keep the editor closed during setup if it saves automatically.

## Verify a change

From the repository root, run the following commands. The first refreshes every bundled copy. Omit `--sync` for a read-only comparison.

```bash
bash scripts/check-identical-copies.sh --sync
bash pre-commit.sh
```

Pre-commit builds a local helper and runs the hook manifests in temporary profiles. With Node 24 or newer, it also checks pi and OpenCode against the compiled helper. To run the individual package tests and TypeScript checks, use the following loop.

```bash
for package in plugins/{pi,opencode}-{memory,knowledge}; do
  npm ci --prefix "$package" &&
  npm run typecheck --prefix "$package" &&
  npm test --prefix "$package" || exit 1
done
```

### Check the installed plugins

Install both packages in a disposable profile. Join a test broker, start a fresh session and check both command discovery and MCP connectivity.

| Host | Check |
| --- | --- |
| Claude Code | Run `claude plugin list --json` and `claude mcp list`. Look for both enabled plugins and both connected servers. |
| Codex | Run `codex plugin list --marketplace demarkus --json`. Review `/hooks`, then check `/mcp` in a new thread. |
| Cursor | Check both plugins in the IDE. In Cursor Agent, set up [Memory](cursor-memory/README.md#cursor-agent) and [Knowledge](cursor-knowledge/README.md#cursor-agent), then use `mcp list-tools` for each. |
| Antigravity | Run `agy plugin list --json` and check the skills, hooks and Memory server. Use `agy mcp list` for the joined broker. |
| pi | Start `pi --mode rpc` and send `{"type":"get_commands"}`. Look for `soul-status` and `knowledge-join`. Check the servers in `/mcp`. |
| OpenCode | Start a session and check that both plugins activate, both commands appear and both servers connect. |

Fetch the local root with `mark_fetch` and list the test broker's worlds with `mark_worlds`. Record which checks ran through the host. Report direct hook tests, sandbox simulations and any sign-in limits separately. Cowork uses the Claude Code packages and needs its own desktop check.

For an approved write test, check the broker's `published` response and fetch the saved version independently. Cursor Agent and Antigravity can exit successfully even when a tool call was declined.

## Releasing a helper command

1. Ship the backward-compatible Go command in a tools release. Keep the previous plugin bundles working on that release. Every server or client release cuts one too: the release build pins the newest server and client and names them in its release notes, where the pin update reads them. If tests fail in a release run, start the [release workflow](../.github/workflows/release.yml) on `main` by hand once they pass: it releases every version that has no tag yet, and tools again if its last release did not finish.
2. Wait for the [automated pin update](../.github/workflows/plugin-pin-bump.yml), which merges itself once CI passes, and rebase the adapters. To hold a release back, disable that workflow: closing its pull request only delays it. Verify that every bootstrap references the released helper.
3. For a release across all hosts, run `bash .github/scripts/bump-plugin-pins.sh --versions-only` once from the repository root. It increments every plugin patch version and updates the marketplaces and npm lockfiles offline. Hosts need a fresh version to replace a cached package.
4. CI installs the pinned release and upgrades to it through the Claude Code Memory plugin. Exercise adapters that call a new command by hand before publishing them.

### Automatic merge setup

The pin update opens and merges its pull request as a GitHub App, because pull requests opened with the built-in token wait for approval before CI runs. The built-in token then gives the approving review. This needs:

- A private GitHub App owned by the organization, installed on this repository only, with read and write access to contents and pull requests.
- A [workload federation policy](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/creating-a-workload-federation-policy-for-a-github-app) on that app for this repository, workflow `.github/workflows/plugin-pin-bump.yml`, branch `main`, events `schedule` and `workflow_dispatch`.
- The app's client ID in the repository variable `RELEASE_APP_CLIENT_ID`.
- **Allow GitHub Actions to create and approve pull requests** enabled in the repository's Actions settings.

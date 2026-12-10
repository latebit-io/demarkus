# Rebranding the memory and knowledge plugins

Audience: a team that wants the demarkus memory or knowledge plugin for Claude Code, Claude Cowork or Cursor under its own plugin name, generated on its own machines or CI and published from its own marketplace.

The demarkus repository ships no brands. A brand is declared in a small `brands.json` that lives in your repository; the generator (`tools/plugin-prompts`) renders it against an unmodified demarkus checkout at a commit you pin. Staying current is a pin bump plus a regeneration, with no fork and no merge.

## What a brand changes and what it keeps

A brand changes the plugin name, its description, every place the prompts name the plugin, and the session status line (`acme-brain: soul …` instead of `demarkus: soul …`; with `store_noun` set, that word changes too). It keeps, on purpose:

- the `demarkus-plugin` binary, its pinned version in `scripts/bootstrap.sh`, and its download source (the demarkus GitHub releases).
- the state directory `~/.demarkus` and the `DEMARKUS_*` environment variables.

One gate default can differ: `taint_strictness` sets the level the taint guard (a write after the session read untrusted content: web, browser, `curl`, `gh api`) starts from for your users, in place of the upstream `warn`.

| Level | Agent | User |
| --- | --- | --- |
| `ask` | told, and the write waits | approves each write; an approved publish is labeled `source-trust: tainted` |
| `warn` | told | Claude Code shows the warning once per session and set of sources |
| `quiet` | told | shown nothing |
| `off` | not told | shown nothing; the guard does not run |

It is a default, not a lock: a user's `DEMARKUS_TAINT_STRICTNESS` or `~/.demarkus/plugin.taint-strictness` wins. `quiet` differs from `warn` on Claude Code alone; Cursor shows the user no warn. Set the same level on the memory and the knowledge brand: both hook every write, so the generator refuses sibling brands (linked by `memory_plugin_name` or `knowledge_plugin_name`) whose levels differ. The generated README states a level you set, since `off` removes a guard your users would otherwise have. Needs a `demarkus-plugin` release that reads it; an older binary ignores the field and warns.

`consent_mode: "opt-in"` is for teams bound by a privacy law that needs opt-in consent, such as Quebec's Law 25. Every session starts with the brand's store off, and only the user turns it on, by answering a question:

| Brand base | Session starts |
| --- | --- |
| memory | memory off: a consent hook refuses every `mark_*` call, and `ListMcpResourcesTool`/`ReadMcpResourceTool`, on any server but a registered knowledge system or the sibling knowledge plugin, reads included; session start injects nothing from the store, and the journal and recall nudges stay silent |
| knowledge | read-only: reads work; publish, append, archive and applied curate or promote are refused on any server but the local or a registered soul and the sibling memory plugin |

On the user's first message the agent asks, in Claude Code's question dialog (`AskUserQuestion`): "Privacy opt-in: what should be on for this session?". Its checkboxes are `Memory on` and `Brain writes on` (sibling brands share one question, from `consent_plugins` in `brand.json`), each marked `On now.`, `Off now.` or `Off now, on last time.`, then `Always on` and `Leave as is`. A checked store turns on for the session; nothing turns off; `Leave as is` overrides the rest. Each answer saves the project's settings in `~/.demarkus/consent/<surface>/<project>`, where `<project>` is the repository's slug (`demarkus.project` git config, else the origin's repository name, else the checkout's directory name; outside a checkout, the directory's name), the same in every subdirectory of a checkout: `on` or `off`, the store's state after the answer, which the next session's question shows as `on last time`; or `always` when `Always on` was checked with the store, so that project's later sessions start with it on. `always` stays until the file is deleted; a later answer does not clear it, and nothing saves an earlier answer again. Deleting or editing the file outside the plugin drops every answer queued before that and not yet saved, whatever the file holds afterwards: `~/.demarkus/consent/state/<surface>/<project>` keeps the setting's value as the plugin last left it and an epoch renewed on any outside change, and a queued answer saves only in the epoch it was queued in. Deleting that state file drops the queued answers too. A save writes the state before the setting and restores it when the setting write fails, so a failed save changes neither file and the answer stays queued; if the restore fails too, the two disagree and the queued answers are dropped. Two repositories with the same slug share these settings; saves from concurrent sessions take a lock. The first question is asked once a session. It comes back, with the current settings, when a memory call is refused, when a knowledge write is refused, and when a prompt asks to promote or publish while brain writes are off.

The answer counts only when the agent's call, as the session's own transcript records it, has the hook's question as its only question and `questions` as its only field, with exactly the hook's options and no answers the agent filled in; Claude Code's record of the answer must show the same question, the user as its source (`permissionDecision` `accept`, source `user_*`), no idle timeout (`afkTimeoutMs`), and only offered labels. Claude Code can write both the call and the answer to the transcript after the PostToolUse hook, so that hook checks only Claude Code's result (the exact question alone, offered labels, no idle timeout) and queues the settings under `~/.demarkus/consent/pending/<plugin>/`; the next hook saves them once the transcript records that same answer as the user's to an exact call, and drops them otherwise. An answer not saved within a day of being queued is dropped, recorded or not. Queued answers save oldest first; a failed save stays queued for a later hook within that day, and the project's lock keeps two hooks from saving one answer twice. When the queue cannot be written, the PostToolUse hook warns the agent that `Always on` was not saved. When Memory on is checked, the PostToolUse hook adds the memory guidance with the project slug and bound store, read from local configuration; the project root and state, which come from the store, arrive with the user's next message, after the transcript confirms the answer. Text typed into the dialog's own answer box that spells offered labels exactly counts as those labels. Typed text never turns a store on, and neither do subagents, peer or `claude -p` messages. Headless runs use the always-on setting below. Consent lasts for the session; a resumed (`--resume`, `--continue`) or compacted session keeps it, since it is the same transcript. The memory status line says memory is off; the knowledge status line shows reachability only. A consent brand naming a sibling (`memory_plugin_name`, `knowledge_plugin_name`) needs that sibling in the same brands file.

To accept every session in every project, set `DEMARKUS_MEMORY_CONSENT=on` or `DEMARKUS_KNOWLEDGE_CONSENT=on`, or write `on` into `~/.demarkus/plugin-memory.consent` or `~/.demarkus/plugin-knowledge.consent`. The variable set to anything else (`off`) overrides both files and every project's `always`: the store waits for the question.

Limits:

- Claude Code bases only (the generator refuses Cursor ones); sibling brands must share the mode.
- The generator adds the consent hook (`hooks/consent-pre.sh`) to the brand's PreToolUse hooks, ahead of the gate, and `hooks/consent-post.sh` on `AskUserQuestion`. The consent hook fails closed: a missing `demarkus-plugin` binary, an error, or a binary older than consent support (it has no `consent` command) blocks every call it checks, and session start passes `--consent-brand`, which an older binary rejects. In Cowork, which cannot see the host's binary, an opt-in brand's store stays off. Pin `upstream.ref` at a pin bump that ships consent support.
- The consent hook guards the agent's tool calls, not the machine. An agent allowed to run shell commands, or Claude Code's Write and Edit tools outside the project, can still write the settings files under `~/.demarkus`, append to the transcript, or read a local store's files directly; an `env` entry in Claude Code settings can set the consent variables. Restrict those with Claude Code permissions where that matters. It is a client-side guard, not a server-side access control.

The memory MCP server key defaults to `demarkus-memory`, which is what tool names and the `plugin:<name>:demarkus-memory` label show. `mcp_server_key` on a memory brand renames it (`plugin:<name>:memory`, tools `mcp__plugin_<name>_memory__mark_*`, prompts under `/memory/`): the generator rewrites `.mcp.json` (Claude Code) or `mcp.json` (Cursor) and adds `mcp-serve --name <key>`, which records the key under `~/.demarkus` so the destination gate and nudges still recognize the local memory. The key is reserved like `demarkus-memory`: no joined store may use it as a slug. Needs a `demarkus-plugin` release with `mcp-serve --name`; pin `upstream.ref` at a pin bump after that change.

Because the state is shared, a brand replaces the upstream plugin on a machine. Installing both doubles every hook and both fight over one managed server. Tell your users to uninstall `demarkus-memory` and `demarkus-knowledge` before installing the brand.

Brandable bases: `claude-memory`, `claude-knowledge`, `cursor-memory`, `cursor-knowledge`; a `claude-memory` brand runs in Claude Cowork too ([requirements and limits](../claude-code/README.md#claude-cowork)), and a `cowork-memory` brand moves to it. The pi and OpenCode plugins carry their identities in TypeScript and package manifests and cannot be branded by the generator. OpenCode packages bundle the generated prompt files; package installation does not change this boundary.

## The brands file

One entry per plugin you want generated; delete the entries you do not need. This example brands all four:

```json
{
  "brands": [
    {
      "name": "acme-brain",
      "base": "claude-memory",
      "output": "plugins/brands/acme-brain",
      "plugin_name": "acme-brain",
      "knowledge_plugin_name": "acme-knowledge",
      "mcp_server_key": "memory",
      "description": "Acme Brain: local, versioned memory for Claude Code, powered by demarkus.",
      "author": { "name": "Acme", "url": "https://github.com/acme" },
      "homepage": "https://github.com/acme/plugins",
      "repository": "https://github.com/acme/plugins"
    },
    {
      "name": "acme-knowledge",
      "base": "claude-knowledge",
      "output": "plugins/brands/acme-knowledge",
      "plugin_name": "acme-knowledge",
      "memory_plugin_name": "acme-brain",
      "description": "Acme Knowledge: the shared Acme catalog for Claude Code, powered by demarkus."
    },
    {
      "name": "acme-brain-cursor",
      "base": "cursor-memory",
      "output": "plugins/brands/acme-brain-cursor",
      "plugin_name": "acme-brain",
      "knowledge_plugin_name": "acme-knowledge",
      "description": "Acme Brain: local, versioned memory for Cursor, powered by demarkus."
    },
    {
      "name": "acme-knowledge-cursor",
      "base": "cursor-knowledge",
      "output": "plugins/brands/acme-knowledge-cursor",
      "plugin_name": "acme-knowledge",
      "memory_plugin_name": "acme-brain",
      "description": "Acme Knowledge: the shared Acme catalog for Cursor, powered by demarkus."
    }
  ]
}
```

Fields: `name` and `output` are unique per entry; `output` must live under `plugins/brands/` of the demarkus checkout; `plugin_name` is lowercase letters, digits, and hyphens, becomes the `/<plugin_name>:` command prefix, and may repeat across harnesses since each harness has its own marketplace; `memory_plugin_name` and `knowledge_plugin_name` name the sibling plugin on the same harness when you brand both surfaces; `store_noun` and `store_noun_plural` replace the word "soul" in the prompts; `mcp_server_key` (memory bases only) renames the MCP server as described above; `taint_strictness` (`ask`, `warn`, `quiet` or `off`) is the taint guard default described above; `consent_mode` (`opt-in`, Claude Code bases only) starts the store off each session, as described above; `author` (`name` required, `url` optional), `homepage` and `repository` replace the manifest's identity fields, which otherwise keep the demarkus values (URLs must be absolute http(s)). Unknown fields are rejected.

Rendering:

```bash
git clone https://github.com/latebit-io/demarkus && cd demarkus && git checkout <pinned-commit>
cd tools && go run ./plugin-prompts write --brands /path/to/brands.json \
         && go run ./plugin-prompts check --brands /path/to/brands.json
```

`write` renders the prompts with your names, copies `hooks/` and `scripts/` plus the MCP config of a memory base from the base plugin, rewrites the name, description and any set identity fields in the plugin manifest (`.claude-plugin/plugin.json` or `.cursor-plugin/plugin.json`; version and hooks untouched), and writes a README and `context/brand.json` (the status line's words and the taint default, read by the helper) into each `output`. A base missing any of those files fails the render. Every directory under `plugins/brands/` is managed: `write` deletes files and directories no configured brand produces, including the whole directory of a brand removed from the file, and `check` reports them as drift. Both need the full checkout, since the copied files come from the base plugin.

## Publishing from your own repository

Layout in the repository your users will add as a marketplace (a monorepo works; the marketplace files must sit at the repository root):

```text
.claude-plugin/marketplace.json    # Claude Code brands
.cursor-plugin/marketplace.json    # Cursor brands
demarkus-plugins/brands.json
demarkus-plugins/upstream.ref      # one demarkus commit SHA
demarkus-plugins/regen.sh          # the script below
demarkus-plugins/acme-brain/       # generated, committed through a PR
demarkus-plugins/acme-knowledge/
demarkus-plugins/acme-brain-cursor/
demarkus-plugins/acme-knowledge-cursor/
```

Marketplace files, one per harness, hold the repository metadata; `demarkus-plugins/regen.sh` fills their `plugins` arrays from the generated manifests on every run (name, `source`, description, `version`), so a brand removed from `brands.json` disappears from its marketplace and a version bump lands without hand edits. Start each file as:

```json
{ "name": "acme", "owner": { "name": "acme" }, "plugins": [] }
```

The script, `demarkus-plugins/regen.sh`; Go and jq are the only tools:

```bash
#!/usr/bin/env bash
# Render the brands against the pinned demarkus commit, replace the generated
# plugin directories, and rebuild every marketplace entry that points at them.
set -euo pipefail
shopt -s nullglob
here=$(cd "$(dirname "$0")" && pwd) && repo=$(dirname "$here")
up=${DEMARKUS_SRC:-$HOME/src/demarkus}
mkdir -p "$(dirname "$up")"
[ -d "$up/.git" ] || git clone https://github.com/latebit-io/demarkus "$up"
git -C "$up" fetch -q origin && git -C "$up" checkout -q "$(cat "$here/upstream.ref")"
(cd "$up/tools" && go run ./plugin-prompts write --brands "$here/brands.json" && go run ./plugin-prompts check --brands "$here/brands.json")
cd "$repo"
# preflight: every generated harness needs its marketplace file before anything is deleted
for manifest in "$up"/plugins/brands/*/.claude-plugin/plugin.json "$up"/plugins/brands/*/.cursor-plugin/plugin.json; do
  m="$(basename "$(dirname "$manifest")")/marketplace.json"
  [ -f "$m" ] || { echo "regen: $m missing, needed by $manifest" >&2; exit 1; }
done
find demarkus-plugins -mindepth 1 -maxdepth 1 -type d -exec rm -rf {} +
for m in .claude-plugin/marketplace.json .cursor-plugin/marketplace.json; do
  [ -f "$m" ] || continue
  # source may be an object (Cursor); only string sources under demarkus-plugins/ are ours
  jq '.plugins |= map(select(((.source | strings | startswith("./demarkus-plugins/")) // false) | not))' "$m" > "$m.tmp"
  mv "$m.tmp" "$m"
done
for dir in "$up"/plugins/brands/*/; do
  name=$(basename "$dir")
  cp -R "$dir" "demarkus-plugins/$name"
  for manifest in "demarkus-plugins/$name"/.claude-plugin/plugin.json "demarkus-plugins/$name"/.cursor-plugin/plugin.json; do
    [ -f "$manifest" ] || continue
    m="$(basename "$(dirname "$manifest")")/marketplace.json"
    jq --arg src "./demarkus-plugins/$name" --slurpfile p "$manifest" \
      '.plugins += [{name: $p[0].name, source: $src, description: $p[0].description, version: $p[0].version}]' \
      "$m" > "$m.tmp"
    mv "$m.tmp" "$m"
  done
done
```

### Regenerate locally and open a pull request

No CI is required. Bump `upstream.ref` when you want a newer demarkus, then:

```bash
git switch -c chore/demarkus-brands
bash demarkus-plugins/regen.sh
git add demarkus-plugins .claude-plugin .cursor-plugin
git commit -m "chore(plugins): regenerate demarkus brands"
gh pr create --fill
```

A `make brands` target wrapping the script makes an update one command.

### Regenerate in CI

The same script, run by a job that opens a pull request on every change to `brands.json` or `upstream.ref`:

```yaml
name: demarkus brands
on:
  push:
    branches: [main]
    paths: [demarkus-plugins/brands.json, demarkus-plugins/upstream.ref]
  workflow_dispatch:
permissions: { contents: write, pull-requests: write }
jobs:
  generate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with: { go-version: stable }
      - run: DEMARKUS_SRC=/tmp/demarkus bash demarkus-plugins/regen.sh
      - uses: peter-evans/create-pull-request@v6
        with:
          branch: chore/demarkus-brands
          title: "chore(plugins): regenerate demarkus brands"
          add-paths: |
            demarkus-plugins/*
            .claude-plugin/marketplace.json
            .cursor-plugin/marketplace.json
```

Notes:

- Both paths produce the same output; start local, add the job when manual bumps get forgotten.
- Pin `upstream.ref` to a commit made by the upstream pin-bump bot (`chore(plugins): bump managed binaries to latest release`), so the prompts match the binary the plugin bootstraps.
- Pull requests opened with the default `GITHUB_TOKEN` do not trigger other workflows; use a GitHub App token or a PAT if the PR must run your CI.
- The generated directories are build output. Do not hand-edit them; the next regeneration overwrites them. Change the brands file, or the templates upstream.
- Claude Code users run `/plugin marketplace add <org>/<repo>` and `/plugin install acme-brain@acme`. Cursor users import the repository as a marketplace from the plugins panel. A private repository needs git access for every user, since the marketplace add clones it.

## Alternative: brands in a fork

A fork can instead add the same entries as a `brands` list in `plugins/prompt-source/manifest.json` after `targets`, run `go run ./plugin-prompts write` with no flag, commit `plugins/brands/`, and publish through marketplace files in the fork. Staying current is then `git fetch upstream && git merge upstream/main` followed by a regeneration. Prefer the brands file: it needs no merge and keeps the fork's `manifest.json` identical to upstream.

## Customizing beyond the name

The generated directory is a build output; edit the templates under `plugins/prompt-source/`, not the brand. Template text that should differ per brand belongs behind a new brand field: add it to the `brand` struct in `tools/plugin-prompts/brand.go`, thread it through `brandTarget`, and reference it as `{{.Field}}`. That keeps `check` meaningful and every brand renderable from an unmodified checkout.

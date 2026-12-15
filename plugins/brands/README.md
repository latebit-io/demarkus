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

`consent_mode: "opt-in"` is for teams bound by a privacy law that needs opt-in consent, such as Quebec's Law 25. Each session starts with the brand's store off, and only the user turns it on:

| Brand base | Session starts |
| --- | --- |
| memory | memory off: memory calls are refused, reads included; session start and the nudges read nothing |
| knowledge | read-only: reads work, writes are refused |

On the user's first message the agent asks, in Claude Code's question dialog: "acme-brain and acme-knowledge opt-in: what should be on for this session?", naming your plugins. Its checkboxes are `<plugin_name> on` for each opt-in plugin loaded in the session (a sibling appears only when it is installed and enabled), then `Always on` and `Not now`. A ticked plugin turns on for the session, including a resumed one; `Always on` turns every listed plugin on now and in every later session, in every project, whatever else is ticked; the dialog then stops appearing. Right after `Always on`, the agent tells the user once how to be asked again, or, when a set environment variable overrides the switch, that later sessions follow it. Each store is asked once per session: until its exact question has been asked, the next prompt and any refused memory call or knowledge write carry it. After that, including after `Not now`, a dismissed dialog or an unticked box, refusals tell the agent to carry on without the store and that a new session asks again. A question the agent changed, or one that timed out while the user was away, does not count as asked. Only the user's own answer counts, as Claude Code records it in the session transcript; typed text, subagents and tool output never turn a store on. Each plugin's session start records that it is loaded under `~/.demarkus/consent/sessions/`, pruned after 30 days.

On Cursor there is no question dialog, and the app does not run `sessionStart` for each new chat, so the question comes at first use. A chat's first memory call (or knowledge write) is refused, and the refusal tells the agent to ask exactly: "acme-brain opt-in: may acme-brain read and write your memory in this chat? Reply "yes" (this chat), "always" (every chat, every project) or "no"." The knowledge plugin asks its own question at its first refused write. Nothing is held back and nothing is retyped: after `yes` or `always` the agent retries. The agent cannot answer: a prompt hook reads what the user types and the chat's transcript, and a `yes`, `always` or `no` (quotes and a final `.` or `!` ignored) counts only when the agent's last message, before the reply, is one plugin's question, word for word and nothing else; it answers that question. A message that adds anything to the question, or a later turn, even one cut short, leaves the reply unrecorded, and an unreadable transcript line records nothing. The answer is recorded for that chat (Cursor's conversation id, under `~/.demarkus/consent/chats/`, pruned after 30 days). Each store is asked once per chat: later refusals, or any after `no`, tell the agent to carry on without it and never ask again or offer a reply. A store's first answer holds for the chat, so a `no` stays a `no` even if the question is shown again; a new chat asks again. A question the agent never showed does not count as asked: the next refusal asks again. After `always`, the next call is refused once, then retried (Cursor drops messages on allowed calls): saved, it tells the agent to tell the user that the store is on in every chat and project and how to be asked again; overridden by a set environment variable, or not saved, it still turns this chat on and tells the user that later chats ask again; if that notice cannot be cleared, calls stay refused, saying so, until `~/.demarkus/consent` is writable again; answering `always` in a later chat tries the save again. The save is never retried, so it cannot overwrite a setting changed after the answer. A store already on everywhere (`always`, or the environment variable) is never asked.

Each answer saves the project's setting in `~/.demarkus/consent/<surface>/<project>`: `on` or `off`, shown in the next session's question as "on last time". `Always on` (Claude Code) and `always` (Cursor) instead write `on` to the store's every-project switch, `~/.demarkus/plugin-memory.consent` or `~/.demarkus/plugin-knowledge.consent`, shared by both hosts, so every later session and chat in every project starts on; Claude Code writes it by the end of the agent's turn, once the session records the answer; if the write fails, the user sees a warning at the end of each turn while it is retried, for up to a day. While it is on, each session's guidance tells the agent how to go back. Delete the file to be asked again; an answer queued before the deletion is not saved, unless its save was already running as the file was deleted (delete it again if it comes back). `<project>` is the `demarkus.project` git config, else the origin's repository name, else the main checkout's directory name (a linked worktree's too); outside a checkout, the directory's name.

To accept every session in every project without the question, set `DEMARKUS_MEMORY_CONSENT=on` or `DEMARKUS_KNOWLEDGE_CONSENT=on`, or write `on` into the switch file yourself; headless runs (`claude -p`), which cannot answer the question, rely on this. The variable set to anything else overrides the switch file.

Limits:

- Sibling brands must share the mode and be in the same brands file.
- On Cursor, asking is up to the model; the enforcement is not. A store stays off until the user's own reply, and `yes` sent right after the question counts, whatever the user meant by it. The agent controls when the question appears, though only the user can answer it. The legacy `cursor-agent` CLI's print mode (`-p`) runs no prompt hook, so memory calls there stay refused unless a setting turns them on.
- It fails closed: a missing `demarkus-plugin` binary, or one without consent support, blocks every call the consent hook checks. In Cowork, which cannot see the host's binary, the store stays off. Pin `upstream.ref` at a pin bump that ships consent support.
- It guards the agent's tool calls, not the machine: shell commands, Write or Edit outside the project, or an `env` entry in Claude Code settings can change the settings files or variables. Restrict those with Claude Code permissions where that matters.

`consult_first` (knowledge bases only) lists the live sources an agent must not query before it reads the knowledge system: an incident tracker, an issue tracker, chat search, monitoring. Without a list, an agent with such a connector answers organizational questions from the connector and never reads what the knowledge system already records. Each source has a name and regular expressions for its tool names:

```json
"consult_first": [
  { "source": "Incident tracker", "tools": ["mcp__incident_io__.*"] },
  { "source": "Slack", "tools": ["mcp__.*Slack__slack_search_.*"] }
]
```

The list is written to `context/brand.json`. The check that reads it ships in every knowledge plugin, branded or not, and is described in the [knowledge plugin README](../claude-code-knowledge/README.md#consult-first-check): what it refuses, once per turn, how it fails open, how a user turns it off, and its limits. A user's own list in `~/.demarkus/plugin-knowledge.consult-first` adds to the brand's.

Patterns:

- A pattern is a Go regular expression matched against the whole tool name, `mcp__<server>__<tool>`. `write` and `check` reject one that does not compile or that is empty.
- Server names differ per harness and per MCP configuration, so each brand entry carries its own patterns.
- List the tools that read or search. A listed tool that posts or edits is refused once per turn too.
- A `mark_*` tool is never refused, whatever the patterns say.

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
      "description": "Acme Knowledge: the shared Acme catalog for Claude Code, powered by demarkus.",
      "consult_first": [
        { "source": "Incident tracker", "tools": ["mcp__incident_io__.*"] }
      ]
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

Fields: `name` and `output` are unique per entry; `output` must live under `plugins/brands/` of the demarkus checkout; `plugin_name` is lowercase letters, digits, and hyphens, becomes the `/<plugin_name>:` command prefix, and may repeat across harnesses since each harness has its own marketplace; `memory_plugin_name` and `knowledge_plugin_name` name the sibling plugin on the same harness when you brand both surfaces; `store_noun` and `store_noun_plural` replace the word "soul" in the prompts; `mcp_server_key` (memory bases only) renames the MCP server as described above; `taint_strictness` (`ask`, `warn`, `quiet` or `off`) is the taint guard default described above; `consent_mode` (`opt-in`) starts the store off each session (each chat on Cursor), as described above; `consult_first` (knowledge bases only) lists live sources, each a `source` name (letters, digits, spaces and `.&/+'-`, at most 40 characters) and its `tools` patterns, as described above; `author` (`name` required, `url` optional), `homepage` and `repository` replace the manifest's identity fields, which otherwise keep the demarkus values (URLs must be absolute http(s)). Unknown fields are rejected.

Rendering:

```bash
git clone https://github.com/latebit-io/demarkus && cd demarkus && git checkout <pinned-commit>
cd tools && go run ./plugin-prompts write --brands /path/to/brands.json \
         && go run ./plugin-prompts check --brands /path/to/brands.json
```

`write` renders the prompts with your names, copies `hooks/` and `scripts/` plus the MCP config of a memory base from the base plugin, rewrites the name, description and any set identity fields in the plugin manifest (`.claude-plugin/plugin.json` or `.cursor-plugin/plugin.json`; version and hooks untouched), and writes a README and `context/brand.json` (the status line's words, the taint default and the consult-first list, read by the helper) into each `output`; a brand with `consent_mode` also gets its hook entries. A base missing any of those files fails the render. Every directory under `plugins/brands/` is managed: `write` deletes files and directories no configured brand produces, including the whole directory of a brand removed from the file, and `check` reports them as drift. Both need the full checkout, since the copied files come from the base plugin.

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

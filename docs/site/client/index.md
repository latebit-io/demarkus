# Use the Clients

This section covers the three Demarkus client tools: the CLI (`demarkus`), the TUI browser (`demarkus-tui`), and the MCP server (`demarkus-mcp`). Each tool is built on the same Mark Protocol client layer and can be used together.

## Overview

- **CLI** (`demarkus`): scripting, automation, and publishing
- **TUI** (`demarkus-tui`): interactive terminal browser with link navigation
- **MCP** (`demarkus-mcp`): exposes Mark Protocol as tools for LLM agents

If you're new, start with the CLI and confirm you can fetch a document.

## CLI (`demarkus`)

The CLI supports `FETCH`, `LIST`, `VERSIONS`, `PUBLISH`, `APPEND`, and `ARCHIVE`.
Use `query`, `diff`, and `reads` to extract records for scripts. The CLI can
also edit documents, browse graphs, search, and watch a Soul for changes.
[Knowledge access](../tools/index.md#terminal-access) is read-only.

### Common commands

```bash
# Fetch a document
demarkus --insecure mark://localhost:6309/index.md

# List a directory
demarkus --insecure -X LIST mark://localhost:6309/
demarkus --insecure -X LIST -page-size 250 -cursor '<next-cursor>' mark://localhost:6309/

# Create a document (0 means it must not exist yet)
demarkus --insecure -X PUBLISH -expected-version 0 -auth $TOKEN -body "# Hello" mark://localhost:6309/hello.md

# Replace version 1
demarkus --insecure -X PUBLISH -expected-version 1 -auth $TOKEN -body "# Hello again" mark://localhost:6309/hello.md

# Append; the current version is looked up when -expected-version is omitted
demarkus --insecure -X APPEND -auth $TOKEN -body "One more line." mark://localhost:6309/hello.md

# View version history
demarkus --insecure -X VERSIONS mark://localhost:6309/hello.md

# Fetch a specific version
demarkus --insecure mark://localhost:6309/hello.md/v1
```

The exit code is 0 for `ok`, `created` and `not-modified`. Any other status, a conflict or a missing document for example, still prints the response body and exits 1, so scripts can detect a refused request.

### Extract data for scripts

Use `demarkus query` for one document or a directory. A trailing slash
walks that directory recursively, following LIST pagination. The default
output is one JSON object per line for the latest visible revision of
each document. A scan fetches document bodies to extract links and titles
and leaves the bodies out of the output.

```bash
demarkus query mark://docs.example/guide.md
demarkus query -where status=draft -where project=pilot mark://docs.example/
demarkus query -format urls -where tag=go mark://docs.example/handbook/
demarkus query -format tsv -history mark://docs.example/guide.md
demarkus diff -from 2 -to 5 mark://docs.example/guide.md
```

For Knowledge, pass `-knowledge SYSTEM` after the subcommand or set
`DEMARKUS_KNOWLEDGE_SYSTEM` to a joined name or an HTTPS gateway. One
command can scan every world your login can read. The examples below
pass the extracted records to `jq` for field selection.

```bash
export DEMARKUS_KNOWLEDGE_SYSTEM=https://knowledge.demarkus.io
demarkus -json | jq -r '.worlds[].url'
demarkus query -all -where topic=payments -where status=accepted
demarkus query -all -history -since 2026-12-01 -until 2026-12-02 |
  jq -c '{day, world, path, version, user, agent, status, topics}'
demarkus query -all -history -links -since 2026-12-01 |
  jq -c 'select(.change == "added") | {day, world, from, to, rel, user, agent}'
unset DEMARKUS_KNOWLEDGE_SYSTEM
```

| Field or option | Meaning |
| --- | --- |
| `world`, `path`, `url` | Source world or direct authority, decoded document path, and Mark URL |
| `version`, `modified`, `day` | Stored revision number, modification time and UTC day |
| `user`, `agent` | Verified writer when available and the recorded agent. An empty user means the server supplied no verified person. |
| `title`, `tags`, `metadata` | Document title, original tags and full response metadata |
| `status`, `topics` | First `status:` tag value, plus a separate array of lowercase plain tags and `topic:` values |
| `archived` | Current archive state. Add `-include-archived` to include archived documents. |
| `links` | Unique outgoing target and relation pairs in the revision, including external links |
| `-history` | Emit retained versions oldest first within each document. `changes` gives added and removed links. |
| `-links` | Emit one row per link. `change` is `present`, or `added` and `removed` with `-history`. |
| `-where key=value` | Require an exact metadata value. Repeat for AND. `status`, `topic` and `tag` match case-insensitively. Use `meta.tags` to match the full stored value. |
| `-since` and `-until` | Inclusive start and exclusive end, as UTC dates or RFC3339 timestamps. Filters apply to each revision. |
| `-format` | `jsonl`, `json` for an array, `tsv` with a header, or `urls` for documents. Historical URLs include `/vN`. |

Each link row contains `world`, `from`, `to`, `rel`, `change`, `version`,
`modified`, `day`, `user` and `agent`. The writer fields describe the
source revision. Version 1 introduces all its links. If retention removed a predecessor,
`changes.known` is false and the additions and removals are unknown.
In `-history -links` mode the CLI skips those unknown changes and exits
nonzero with a diagnostic. Repeated references to the same target and
relation count as one link. A removed link that reappears is an addition.

Scans use the existing read APIs, skip generated graph data and respect
access limits. Date and metadata filters run on the client. Large scans
may take time under gateway rate limits. Check the exit code before using
the output, since an interrupted scan may already have written rows.
In shell pipelines, `set -o pipefail` preserves a failed command's status.

Use `-json` on a regular read for `status`, `metadata` and `body`, plus
`entries`, `versions`, `matches` or `worlds` where applicable. Direct reads
of non-UTF-8 bodies return `body_base64`. Graph JSON includes `nodes`,
`edges` and `complete`. `demarkus diff` defaults to the last two retained
versions and prints a unified diff. Its `-json` output includes the before
and after metadata, so a metadata-only change remains visible.

### Extract read events

The Mark protocol has no per-world read counter. If you have a Demarkus
server log, `demarkus reads` extracts FETCH events from structured text
or JSON Lines. It accepts a log file or standard input and supports the
same time window as `query`.

```bash
demarkus reads -since 2026-12-01 server.log
demarkus reads - | jq -c 'select(.confirmed) | {day, world, path}'
```

Each input event needs `time`, `world`, `verb` and `path`. The optional
`msg` field must equal `request`. Only `status=ok` sets `confirmed` to
true. Standard request logs may record attempts without a result. These
rows have `confirmed=false`. Health probes are excluded. Automated reads
such as crawls and scans can appear alongside human requests.

### Watch for changes

```bash
# One line per change under a prefix: cursor, op, path, version, hash, agent
demarkus watch --insecure mark://localhost:6309/agents/me/inbox/

# Resume after the last cursor you processed
demarkus watch --insecure -since 3f9a1c2b4d5e:42 mark://localhost:6309/agents/me/inbox/

# A live view wants current state, not history: when behind, take the newest change per path
demarkus watch --insecure -coalesce mark://localhost:6309/agents/me/inbox/
```

A watch prints hints, not content: fetch the path (or the hash) for the body. It reconnects on its own after a server restart or a lost connection; a line whose op is `resync` means the server could not resume from the cursor and anything derived from earlier lines is stale. The prefix need not exist yet, so an agent can watch its inbox before the first message.

### Writes are version checked

`PUBLISH` needs `-expected-version`: `0` creates and fails if the document exists, `N` replaces version `N` and fails if someone else wrote in between. `-force` skips the check and overwrites whatever is there; seeding scripts use it.

When the version is stale the CLI does what the MCP tools do: it fetches the version you started from and the current one, merges your body into it, prints the merged candidate on stdout and the facts on stderr, and exits 1. Nothing is published. Review the candidate, then publish it with the version the notice names:

```bash
demarkus -X PUBLISH -expected-version 3 -auth $TOKEN -body "$(cat edited.md)" mark://host/doc.md > candidate.md
# [merge-candidate] your-version=3 current-version=4 publish-at-version=4 has-markers=false
demarkus -X PUBLISH -expected-version 4 -auth $TOKEN mark://host/doc.md < candidate.md
```

`has-markers=true` means both sides changed the same lines and the candidate holds conflict markers to resolve first. `-on-conflict fail` prints the bare `conflict` status instead of merging.

A write lands the same from the CLI as from the MCP tools. A version-checked `PUBLISH` that creates a document adds its bullet to the nearest hub (`index.md`) above it, and an `ARCHIVE` drops the bullets that only linked the document; each hub edit, a document no hub reaches, style findings, the metadata keys an update kept and the tags it dropped are reported on stderr as `demarkus: ...` lines.

An update keeps the metadata you do not name. `-meta key=value` sets one key, `-meta key=` removes it:

```bash
demarkus -X PUBLISH -expected-version 4 -auth $TOKEN -meta importance=0.8 -meta description= -body "$(cat edited.md)" mark://host/doc.md
```

`retention`, `content-check-override`, `near-duplicate-override` and the writer's `agent` and `user` count for one write and are never kept. `source-trust` is kept until you remove it. If the replaced version cannot be read, nothing is published. `-replace-metadata` keeps the version check but stores exactly the `-meta` you give, so a token without read access can still update. `-force` is the bare verb: it touches no hub and replaces the whole metadata map with what you give.

A write is sent once. If its response is lost, the CLI looks at the document and reports success when the write is there; when it cannot tell, the error says the write may have landed. Fetch the document before retrying, because a resend would conflict with the first attempt.

### Edit a document

Opens a document in `$EDITOR` (falls back to `vi`), then publishes changes when you exit the editor, checked against the version you opened and carrying the document's tags and other metadata. `retention` and the `agent` and `user` of the version you opened are not carried: an edit never prunes history or claims another writer's identity. If the document doesn't exist, creates a new one. Empty documents are rejected.

Your work is never lost: if someone else published while you were editing, the merged candidate is written to a temporary file; if the publish fails for any other reason, your edits are. Either way the message names the file.

```bash
# Edit an existing document
demarkus edit --insecure -auth $TOKEN mark://localhost:6309/hello.md

# Create a new document (opens empty editor)
demarkus edit --insecure -auth $TOKEN mark://localhost:6309/new-doc.md
```

### Graph crawl

```bash
demarkus graph --insecure -depth 3 mark://localhost:6309/index.md
```

`demarkus graph` exits nonzero if it cannot read the starting page. If
only a linked page fails, it returns the partial graph and exits zero.
With `-json`, check `complete` and the individual node errors as well as
the exit code. This applies to direct and Knowledge crawls.

The CLI, TUI and MCP tools share `~/.mark/graph.json` for direct browsing.
Each crawl updates the graph. The MCP tools can also load a verified
`/graph/manifest.md` snapshot or fall back to `/graph.md`. A newer source
revision can replace older links. When an authored index is archived,
the current directory listing supplies the live links.

For an address like `mark://team/docs`, relative links can point to
different places depending on whether `docs` is a document or a directory
with an authored index. The clients check with `LIST` when needed. If the
check fails, the TUI still shows the document and a warning. You can open
absolute links, including paths starting with `/`. Relative links stay
disabled until you reopen the page and the check succeeds.

`mark_graph` reports an incomplete crawl when that check fails.
`mark_explore` can still show the document and available backlinks, with
a warning. None of these reads updates the document's outgoing links.
Retry when `LIST` works, or use `mark://team/docs/` for a known directory.

For large directories, the TUI requests a paginated listing. If that
request fails, the error view shows a read-only preview of the filenames
already fetched. The preview leaves your history and graph unchanged.
Press `Esc` to return to the previous page.

#### Upgrading or rolling back the shared graph

Update `demarkus`, `demarkus-tui` and `demarkus-mcp` together. They read
version 4 caches and write version 5 when they need to remember directory
link bases or links from an archived index. Older clients cannot open
version 5, even after all three binaries are rolled back.

If you may need to roll back, stop all three clients and make a private
backup of `~/.mark/graph.json` before upgrading. To roll back, stop the
clients again, set the version 5 file aside, then restore the version 4
backup or start with an empty cache and recrawl. Changes recorded only in
version 5 stay in that file. The documents on the Soul are unaffected.

### Open Knowledge Format codec

`demarkus okf` interoperates with [Open Knowledge Format (OKF) v0.1](https://github.com/GoogleCloudPlatform/knowledge-catalog) bundles: directories of markdown files with YAML frontmatter. A demarkus document is content-compatible with OKF; the codec moves whole bundles in and out of a world.

```bash
# Validate a bundle for OKF v0.1 conformance
demarkus okf validate ./my-bundle
demarkus okf validate --strict ./my-bundle   # warnings become failures

# Import a bundle into a world (sanitizes/caps metadata, rewrites links)
demarkus okf import ./my-bundle mark://localhost:6309/imported
demarkus okf import --dry-run ./my-bundle mark://localhost:6309/imported

# Export a world subtree back out as a conformant bundle
demarkus okf export mark://localhost:6309/imported ./exported
```

`import`/`export` accept `-auth <token>` and `--insecure` like the other write commands. Import is an upsert: re-importing an unchanged bundle creates no new versions (content-hash dedup). See [Markdown Reference → OKF compatibility](../reference/markdown.md#open-knowledge-format-okf-compatibility).

## TUI (`demarkus-tui`)

Run `demarkus-tui` to choose a configured local or remote Soul, a joined
Knowledge system, a bookmark, or a saved recent address. Press `f` for
a direct Mark URL. Alternatively, open a document from the shell.

```bash
demarkus-tui -insecure mark://localhost:6309/index.md
demarkus-tui -knowledge https://knowledge.demarkus.io
demarkus-tui -knowledge https://knowledge.demarkus.io mark://payments/
```

The same controls work inside a Soul and a Knowledge world. On a narrow
terminal the side panels fill the screen. Esc returns to the document.

### Keyboard highlights

| Keys | Action |
| --- | --- |
| Tab and Enter | Select and open links |
| `[` and `]` | Go back and forward. Esc dismisses errors, bookmarks or panels. |
| `f` and Ctrl+O | Edit the address or return home |
| `e` | Browse files beside the page. Right enters a directory, Left goes up, Enter opens the selected page. |
| `l` and `n` | List the current directory or load the next page |
| `/` | Search the active Soul or all readable worlds. Use the arrows to preview a match, then Enter to open it. Enter without a selection opens all results. |
| `v` and `D` | Browse retained versions and compare a selected revision with the previous retained version |
| `R` | Show cached incoming and outgoing links beside the document |
| `d`, `r` and `t` | Browse the graph, relations and topology |
| `b`, `B` and `u` | Toggle a bookmark, open bookmarks or see recent pages |
| `y` and `Y` | Copy the URL or a shell command via the terminal clipboard (OSC 52) |
| Ctrl+T and `T` | Duplicate the current page or open the selected link in a new tab |
| Ctrl+N, Ctrl+P and Ctrl+W | Next tab, previous tab and close tab |
| Ctrl+S | Save tab and recent addresses for `-restore` |
| `w` | Return to the Knowledge worlds list |
| `?` and `q` | Show help and quit |

Save explicitly with Ctrl+S and run `demarkus-tui -restore` for direct
tabs or `demarkus-tui -knowledge SYSTEM -restore` for one Knowledge login.
A direct restore ignores `DEMARKUS_KNOWLEDGE_SYSTEM`. The browser reopens
the active tab first and loads the others on demand.
The private `tabs.json` file holds addresses and the selected tab index.
Document bodies, typed searches, URL fragments and credentials stay out
of the file. Direct sessions use `~/.mark/`. Each Knowledge login has its
own directory under `~/.mark/knowledge/browser/`.

When logins change, the TUI makes one final attempt to save pending
graph changes to the previous login's cache. Each save from document
navigation waits up to three seconds for locks. If the final write
fails, the TUI warns on standard error. Reopen the affected pages to
rebuild their links.

Home uses the local Soul and direct Mark entries in the plugin registry
when present. An entry's self-signed TLS setting and token apply only to
its configured host and port. For a direct URL supplied on the command
line or typed at home, `DEMARKUS_AUTH` applies only to that host.
For a Soul with a configured token file, `Y` copies a command with
`-auth-file` and the absolute file path. The CLI reads the token when
you run the command. The token stays off the clipboard. Use `-home` to
start at home when the shell has selected a default Knowledge system.

### External links

The TUI follows `mark://` links internally. Links to `http`, `https`, `gemini`, and `mailto` URLs are opened in the system's default handler (`open` / `xdg-open` / `rundll32`). Selected external links are shown in the status bar with an `↗` prefix to distinguish them from internal navigation.

Configure the scheme allowlist with `-external-links`:

```bash
# default: open http/https/gemini/mailto
demarkus-tui mark://localhost:6309/

# only http and https
demarkus-tui -external-links "http,https" mark://localhost:6309/

# disable external launching entirely; non-mark links report an error
demarkus-tui -external-links "" mark://localhost:6309/
```

URLs are passed as argv arguments to the system handler; no shell is invoked. Schemes not in the allowlist (including `file:`, `javascript:`, `data:`) are rejected before any process is spawned. See [Security Model](../security/index.md#external-links-in-the-tui) for details.

## MCP (`demarkus-mcp`)

The MCP server exposes Demarkus as tools for LLM agents over stdio.

```bash
demarkus-mcp -host mark://localhost:6309 -insecure
```

When `-host` is provided, tools accept bare paths (e.g. `/index.md`) instead of full URLs.

`-profile lean` omits the operator and federation tools (`mark_discover`, `mark_graph_export`, `mark_graph_publish`) so hosts that load every schema on every turn pay less; the plugin launcher uses it. The default `full` keeps all 16.

The 16 registered tools are `mark_fetch`, `mark_list`, `mark_explore`, `mark_versions`, `mark_lookup`, `mark_publish`, `mark_append`, `mark_archive` (one document, or with `recursive` a directory, `expected_docs` refusing a sweep whose live count moved; ancestor hubs drop the bullets that linked it), `mark_discover`, `mark_graph`, `mark_backlinks`, `mark_graph_export`, `mark_graph_publish`, `mark_doctor` (a read-only hygiene audit of a store or directory), `mark_curate` (style findings and a proposed edit or split of one document, or for a directory the findings `mark_doctor` marks fixable, up to 100 writes; written only with `apply` and the proposal hash), and `mark_promote` (one phase of a promotion to a shared knowledge system: `stage`, `dry_run`, `apply`, `stamp`, `refresh`; a broker serves its side's phases). Brokered knowledge systems drop `mark_graph_publish` and add `mark_worlds` (the world directory) and `mark_presence` (who used the system lately), for 17 in total; there `mark_lookup` without a `url` searches every readable world. `mark_list` returns one bounded page; when `complete` is false, pass `next-cursor` back as `cursor`. `mark_lookup` looks up documents by subject against the server's catalog, the whole `-host` store when `url` is omitted (declared tags + title, ranked by importance); with `match: "body"` it also matches section text and returns `path#anchor` rows with a snippet, so the next call is one section fetch. The `mark_graph` tool crawls and persists the document graph; `mark_backlinks` queries it for reverse links. `mark_graph_export` renders the graph as publishable markdown; `mark_graph_publish` exports and publishes in one step so other agents can discover the topology without recrawling. It is the only tool that writes graph data: the document tools refuse `/graph.md`, `/graph/manifest.md`, `/graph/shards/` and `/graph/worlds/`, and a recursive archive skips them.

## Accessing Private Servers

All three clients support read authentication for servers with protected paths. Tokens are resolved in this order: explicit token flag (CLI: `-auth`, MCP: `-token`; TUI has no token flag) > `DEMARKUS_AUTH` env var > stored token from `~/.mark/tokens.toml`. The flag and `DEMARKUS_AUTH` are sent to one host only: the server you named (CLI), the first server you open (TUI), or the `-host` server (MCP). Servers reached through links or crawls receive only their own stored token.

### Store a token once

```bash
demarkus token add mark://private.example:6309 <raw-token>
```

After this, all clients automatically use the token when accessing that server; no extra flags needed.

### CLI

```bash
# Uses stored token automatically
demarkus --insecure mark://private.example:6309/internal/doc.md

# Or pass explicitly
demarkus --insecure -auth <raw-token> mark://private.example:6309/internal/doc.md
```

The `edit`, `graph`, `info`, and `bookmark` subcommands also use stored tokens.

### TUI

```bash
demarkus-tui --insecure mark://private.example:6309/internal/doc.md
```

The TUI loads tokens fresh on each navigation, so tokens added via CLI while the TUI is running are picked up immediately.

### MCP

```bash
# Token for the -host server only
demarkus-mcp -host mark://private.example:6309 -token <raw-token> -insecure

# Or rely on stored tokens (per-host resolution)
demarkus-mcp -host mark://private.example:6309 -insecure
```

The MCP server resolves tokens per-host: on the `-host` server the `-token` flag takes precedence, then `DEMARKUS_AUTH`; every other host gets only its stored token. Without `-host`, the flag and env var are unused.

## Related Tools

- [Token Tooling](../tools/index.md)

## Next Steps

- [Run a Server](../server/index.md)
- [Deploy with TLS](../deployment/index.md)
- [Configuration Reference](../reference/index.md)

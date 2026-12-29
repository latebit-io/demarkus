# Tools

This section covers the supporting tools that ship with Demarkus: the **broker** that fronts a knowledge system, **token generation** for capability-based authentication, and **direct-to-store publishing** for read-only servers.

## Broker (in `demarkus-knowledge`)

The broker is the front door of a knowledge system and runs in the same process as the worlds it serves: it authenticates people and agents with OIDC and exposes every world through one MCP-over-HTTPS gateway that agents join with `/knowledge-join`. Writes run under the identity's grant, checked against each world's `allow` and `writeScope`; no per-world token is minted. On top of the per-world tool surface it adds `mark_worlds` (the world directory, with per-world write access) and `mark_presence` (who used the system lately, and from which clients), and `mark_lookup` without a `url` searches every readable world with a single merged, globally limited result.

A world's `name` in the broker config is the host of every `mark://<name>/<path>` tool URL and part of a Secret name, so it must be a DNS label: lowercase letters, digits and hyphens, at most 63 characters, no hyphen at either end. The broker refuses to start on anything else and never rewrites a name, because that would rename the Secrets behind it. In tool URLs the world name is case insensitive: `mark://Team-A/x` reaches `team-a`.

See `knowledge/cmd/demarkus-knowledge/MCP-API.md` for the full tool contract and the Helm chart README (`deploy/helm/demarkus-knowledge-server/`) for deployment.

## Terminal access

Run `demarkus knowledge systems` to list joined slugs with a URL in
`~/.demarkus/knowledge-urls`. For scripts, `demarkus knowledge systems -json`
returns each `slug` and its HTTPS `origin`. Use a slug or an HTTPS gateway
URL with either client. Signing in with a URL works without an agent plugin.
Open the verification page and enter the code printed by the CLI.

```sh
system=https://knowledge.demarkus.io
demarkus knowledge login "$system"
demarkus knowledge worlds "$system"
demarkus knowledge search -limit 5 -match body "$system" "payment retries"
demarkus-tui -knowledge "$system"
```

Choose a name from the world column. Use it as the host in a regular
`mark://` address and select the system with `-knowledge`. For example,
if your system has a `payments` world, open it with either client.

```sh
demarkus -knowledge "$system" mark://payments/
demarkus-tui -knowledge "$system" mark://payments/
```

A world or directory opens its authored `index.md` when present. Otherwise
you see a generated directory. Relative links and links to other worlds
stay on the selected gateway. Set `DEMARKUS_KNOWLEDGE_SYSTEM` to the
slug or HTTPS origin to select it for the shell. An explicit `-knowledge`
takes precedence. With neither set, a Mark URL opens a direct Soul.
Unset `DEMARKUS_KNOWLEDGE_SYSTEM` before direct operations such as
`edit`, `watch` or importing and exporting OKF bundles.

### Reading from the CLI

The CLI writes the page to standard output. Add `-v` to see status and
metadata on standard error. A bare `demarkus -knowledge "$system"` shows
the worlds table. The gateway returns text, including a notice for binary
documents, and makes hidden characters visible.

```sh
demarkus -knowledge "$system" -v mark://payments/
demarkus -knowledge "$system" 'mark://payments/index.md#decisions'
demarkus -knowledge "$system" -X LIST -page-size 20 -v mark://payments/
demarkus -knowledge "$system" -X VERSIONS mark://payments/index.md
demarkus lookup -knowledge "$system" -query "payment retries" mark://payments/
demarkus info -knowledge "$system" mark://payments/
demarkus bookmark add -knowledge "$system" mark://payments/
demarkus bookmark list -knowledge "$system"
demarkus graph -knowledge "$system" -depth 1 mark://payments/
```

For another LIST page, add `-cursor 'VALUE'` using the previous
`next-cursor`. Keep the same directory and `-include-archived` setting.
The existing `knowledge list`, `knowledge fetch` and `knowledge versions`
commands still work.

Use `lookup` to search one world and `knowledge search` to search across
worlds. A partial search lists the worlds that failed. The default
`-match catalog` searches titles and tags. Use `-match body` to include
section text. Run `demarkus knowledge --help` for scope and filter options.
`knowledge search` needs a knowledge server at 0.107.0 or later.

### Extracting records

```sh
export DEMARKUS_KNOWLEDGE_SYSTEM="$system"
demarkus -json
demarkus query -where status=accepted mark://payments/
demarkus query -all -history -since 2026-12-01
demarkus query -all -history -links -since 2026-12-01
demarkus diff -json mark://payments/index.md
unset DEMARKUS_KNOWLEDGE_SYSTEM
```

`query` streams JSON Lines with the source world, document path, revision,
UTC timestamp, verified user when available, agent, tags, metadata and links.
`-history` emits each retained revision. Add `-links` to emit individual
link additions and removals. See [Extract data for scripts](../client/index.md#extract-data-for-scripts)
for field definitions, filters and output formats. Read events require a
[supplied log](../client/index.md#extract-read-events).

### Browsing in the TUI

Start with `demarkus-tui -knowledge "$system"`. Press Tab to select a world
and Enter to open it. The usual document shortcuts work inside the world.

| Keys | Action |
| --- | --- |
| Tab and Enter | Select and follow a link |
| `[` and `]` | Go back and forward |
| `f` | Edit the address |
| `b` and `B` | Toggle a bookmark and view bookmarks |
| `d` and `r` | Open the document graph or cached relations |
| `t` | Show topology in the graph |
| `l` and `n` | List the current directory and load its next page |
| `e` and `R` | Browse files or related documents beside the current page |
| `v` and `D` | Browse versions or compare changes |
| `/` then Enter | Search all worlds. Use ↑ or ↓ before Enter to open a previewed result. |
| Ctrl+O | Return to home to choose a Soul or another system |
| `w` | Return to worlds |
| `?` and `q` | Show help and quit |

See [keyboard highlights](../client/index.md#keyboard-highlights) for tabs,
saved sessions and clipboard shortcuts.

The CLI and TUI share private bookmarks and a graph for each system and
login under `~/.mark/knowledge/browser/`. These files can include titles,
addresses and link labels. They stay separate from direct soul data.
The TUI keeps the pages themselves in memory. When the login changes,
the TUI discards pending results and clears the previous login's history
and views. Press `w` to load worlds under the new login. A fresh sign-in
starts with new browser files. Previous files remain on disk.

### Credentials and logout

The CLI and TUI offer read-only Knowledge browsing. The broker issues
tokens with your account's permissions on the selected gateway. Anyone
with a copy could write wherever your account can. For read-only
credentials, sign in with an account that has no write grants.

Both clients share access and rotating refresh tokens in
`~/.mark/knowledge/sessions.toml` (mode `0600`). Keep this file private.
`demarkus knowledge logout "$system"` removes the local entry for that
gateway. Other logins, the plugin registry and broker-side sessions stay
unchanged. If credentials may have been copied, ask the broker operator
to revoke your account's sessions. Issued access tokens can still work
until they expire.

For scripts, set `DEMARKUS_KNOWLEDGE_TOKEN` to a bearer token and
`DEMARKUS_KNOWLEDGE_URL` to its HTTPS gateway. The token overrides the
saved login only for that gateway. Other gateways use their own saved
logins. With a token set, a missing or invalid gateway URL stops the
read. Direct server tokens and `DEMARKUS_AUTH` stay separate.

Sign-ins to the same gateway from one profile run one at a time. You can
keep browsing with your existing login while another sign-in waits for
approval. The CLI checks local storage before sign-in and asks the broker
to revoke a new login if saving it fails. The broker applies its session
limit when it issues the login. At that limit, an interrupted sign-in can
still displace an older login.

If the terminal quits during a refresh, retry the command promptly.
Once the recovery window closes, the client asks you to sign in again
because it cannot tell whether the broker already rotated the token.

## Memory gateway (in `demarkus-knowledge`)

The memory gateway is the knowledge gateway's personal sibling, served by the same process on its own hostname: one OAuth connector URL gives any MCP host (Claude Desktop, Claude Code, Cursor; ChatGPT on a Business, Enterprise, or Edu workspace with admin-authorized Developer mode) a private, versioned memory. Identity maps to exactly one world; reads and writes are locked to it, the memory template is seeded on first access, and dynamic provisioning can create the world itself on first arrival behind a `static | allowlisted | open` gate.

See [Memory Broker](./memory-broker.md) for connector setup per host.

## Token Generation (`demarkus-token`)

The server is secure by default and **denies writes** unless you configure a tokens file. Tokens are capability-based: they grant operations on path patterns, not identities. The server stores **only the SHA-256 hash** of tokens, never the raw secret.

### Labels: give every token a meaningful name

Every token is identified by a **label** that you pick at generation time. Labels are the primary way to reason about tokens in Demarkus: they show up in audit logs on every write operation, they're how you revoke a token later (`demarkus-token revoke -label NAME`), and they live alongside the hashed token in `tokens.toml` as `[tokens.<label>]`.

Pick a label that tells you (or your future self) **who or what uses this token and where**. Good labels: `fritz-laptop`, `ci-deploy`, `claude-code-plugin`. Bad labels: `token1`, `t`, `xxx`.

A descriptive label is how you'll know which entry to revoke when a device is lost or a service is decommissioned.

### Generate a token (publish access)

```bash
./tools/bin/demarkus-token generate -label my-laptop -paths "/**" -ops publish -tokens tokens.toml
```

- `-label` is required.
- The **raw token** is printed once (give it to the client).
- The **hashed token** is appended under `[tokens.<label>]` in `tokens.toml`.
- Every subsequent operation authenticated with this token logs `token_label=my-laptop` in the server audit stream.

### Scope tokens by path

```bash
# Publish-only to everything under /docs/
./tools/bin/demarkus-token generate -label docs-writer -paths "/docs/**" -ops publish -tokens tokens.toml

# Read + publish to everything
./tools/bin/demarkus-token generate -label admin -paths "/**" -ops "read,publish" -tokens tokens.toml

# Read-only access to private paths
./tools/bin/demarkus-token generate -label internal-reader -paths "/internal/**" -ops read -tokens tokens.toml
```

### Allow deleting old versions

A write that sets `retention` permanently deletes older versions, so it needs `prune` besides `publish`. Without it the server answers `not-permitted` and stores nothing. Every other write works with `publish` alone, including updates to a document that was once published with `retention`.

```bash
./tools/bin/demarkus-token generate -label graph-export -paths "/graph.md" -ops "publish,prune" -tokens tokens.toml
```

To give an existing token the permission, add `"prune"` to its `operations` in `tokens.toml`; the server reloads the file by itself. On a knowledge server, list the person's email in `broker.pruners`. That covers every world they can write to, a hosted memory included; nobody has it by default.

### Join URLs (`demarkus-token join`)

A join URL packs the host and token into one paste-able string, so onboarding a device or person is a single step instead of "here's a token, now assemble the flags":

```bash
# Compose with generate: mint a scoped token, wrap it in a join URL
./tools/bin/demarkus-token generate -label phone -paths "/**" -ops publish -tokens tokens.toml \
  | ./tools/bin/demarkus-token join -host kb.example.com
# -> mark://kb.example.com#token=...
```

The recipient pastes it once:

- Claude Code (demarkus-memory plugin): `/soul-join <join-url>` (add `--insecure` for a self-signed server)
- CLI: `demarkus join '<join-url>'` (quote it; the shell would strip the `#fragment`)

The credential rides in the URL fragment, which never appears in any request; still treat a join URL like the token it carries, and send it over a private channel.

`install.sh` prints a ready-made join URL for the freshly installed server at the end of a server install.

### Read tokens (private paths)

By default all paths are public. To protect paths, create a token with the `read` operation:

```bash
# Protect /internal/**: requires a read token for FETCH, LIST, VERSIONS
./tools/bin/demarkus-token generate -label internal-reader -paths "/internal/**" -ops read -tokens tokens.toml

# Full private server: protect everything
./tools/bin/demarkus-token generate -label team-member -paths "/**" -ops "read,publish" -tokens tokens.toml
```

Paths not covered by any read token remain public. The well-known manifest (`/.well-known/agent-manifest.md`) is always accessible.

### Run the server with tokens

```bash
./server/bin/demarkus-server -root /srv/site -tokens /path/to/tokens.toml
```

### Use the token from the client

When accessing protected paths, clients send a token for reads (FETCH, LIST, VERSIONS; LOOKUP filters protected docs out of its results rather than rejecting) and writes (PUBLISH, APPEND, ARCHIVE). The server always allows unauthenticated access to well-known public endpoints like `/.well-known/agent-manifest.md`. The server only authorizes operations permitted by that token's configured capabilities (`ops`). Token resolution follows this precedence: explicit token flag (`-auth` for the CLI, `-token` for MCP) > `DEMARKUS_AUTH` env var > stored token for the host. The flag and env var reach only the origin server; hosts discovered through links get their stored token or none. The TUI has no token flag and relies on `DEMARKUS_AUTH` and stored tokens.

#### Writing to a server

```bash
demarkus --insecure -X PUBLISH -expected-version 0 -auth <raw-token> -body "# Hello World" mark://localhost:6309/hello.md
```

#### Reading from a private server

```bash
# Explicit token
demarkus --insecure -auth <raw-token> mark://localhost:6309/internal/doc.md
```

```bash
# Via environment variable
export DEMARKUS_AUTH=<raw-token>
demarkus --insecure mark://localhost:6309/internal/doc.md
```

```bash
# Via stored token (see below): no flags or env needed
demarkus --insecure mark://localhost:6309/internal/doc.md
```

The TUI and MCP server also use stored tokens automatically:

```bash
# TUI picks up stored tokens for each host it navigates to
demarkus-tui --insecure mark://localhost:6309/internal/doc.md

# MCP uses -token flag, DEMARKUS_AUTH, or stored tokens
demarkus-mcp -host mark://localhost:6309 -token <raw-token> -insecure
```

### Client-side token management

The CLI can store tokens per-server so you don't need to pass `-auth` every time. Stored tokens are used automatically by all three clients (CLI, TUI, MCP) for protected reads and writes. Public paths remain accessible without a token.

```bash
# Store a token for a server
demarkus token add mark://localhost:6309 <raw-token>

# List servers with stored tokens
demarkus token list

# Remove a stored token
demarkus token remove mark://localhost:6309
```

Stored tokens are saved to `~/.mark/tokens.toml` (permissions `0600`).

## Best Practices

- **Use descriptive labels.** `fritz-laptop`, `ci-deploy`, `claude-code-plugin`, never `token1`. Labels are what you'll look up when revoking and what shows up in audit logs.
- **One label per device, service, or agent.** Don't share a token across two machines; give each its own entry so a loss only revokes one.
- **Store tokens securely** (password manager or encrypted secrets store).
- **Scope tokens** to the minimum paths and operations required.
- **Rotate tokens** regularly for long‑lived deployments: revoke the old label and generate a new one.
- **Do not commit** `tokens.toml` to source control.

## Direct-to-Store Publish (`demarkus-publish`)

`demarkus-publish` writes a document directly to a server's versioned content store on disk, bypassing the QUIC protocol. It is designed for two scenarios:

1. **Read-only servers**: when `demarkus-server` runs with `-read-only`, the server cannot accept PUBLISH/APPEND/ARCHIVE. `demarkus-publish` runs as a separate process with filesystem write access and produces the same versioned store layout the server reads.
2. **Local batch publishing**: scripting or migration scenarios where spinning up a server and sending QUIC requests is overkill.

Full versioning is preserved because `demarkus-publish` shares the store logic with the server (`server/internal/store`). Each write creates a new immutable version.

### Flags

- `-root`: content directory (falls back to `DEMARKUS_ROOT` env var, required)
- `-path`: document path starting with `/` (e.g. `/index.md`, required)
- `-body`: document content (reads stdin if omitted)

### Publish inline

```bash
demarkus-publish -root /srv/demarkus/content -path /index.md -body "# Hello"
```

### Publish from a file (via stdin)

```bash
demarkus-publish -root /srv/demarkus/content -path /notes/2026-04-24.md < notes.md
```

Or pipe:

```bash
cat notes.md | demarkus-publish -root /srv/demarkus/content -path /notes/2026-04-24.md
```

### Behavior

- On success: prints `published <path> v<N>` to stderr.
- When the new content matches the current version: prints `unchanged (v<N>)` and exits 0 (no new version).
- Archive and append operations are not supported by this tool; use the `demarkus` CLI against a writable server for those.

See [Security Model → Read-Only Mode](../security/index.md#read-only-mode-maximum-lockdown) for the deployment that pairs with this tool.

## Related

- [Run a Server](../server/index.md)
- [Configuration Reference](../reference/index.md)
- [Install & Build](../install/index.md)

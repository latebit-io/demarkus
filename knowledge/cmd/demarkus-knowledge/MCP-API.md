# Broker MCP API

Operator + developer reference for the 13-tool MCP surface exposed by
the knowledge gateway's `/mcp` endpoint in demarkus-knowledge, the process
that also serves the worlds. Eleven tools mirror the local
`client/cmd/demarkus-mcp` stdio server; `mark_worlds` and
`mark_presence` are broker-only system operations. A document
fetched via the broker and the same document fetched direct-QUIC
produce identical body bytes, version, modified timestamp, etag, and
content-hash. The broker is a wire-shape adapter
(HTTPS/JSON-RPC ↔ QUIC/Mark Protocol), not a content transformation
layer.

For deployment instructions, TLS, and Ingress topology, see
`deploy/helm/demarkus-knowledge-server/README.md` § "Broker and MCP gateways".

## Transport

- **Protocol**: MCP over Streamable HTTP (the MCP spec's preferred
  remote transport).
- **Endpoint**: `POST /mcp` on the broker's HTTP listener, typically
  fronted at `https://mcp.broker.<org>/mcp` by an Ingress. One mux
  serves the management API and both gateways: the memory gateway
  answers its own hostname (`server.memory.publicURL`), the knowledge
  gateway every other host.
- **Auth**: `Authorization: Bearer <id_token>` on every request.
  The broker issues its own signed id_token from every grant
  (authorization code, device code, refresh) and also accepts an
  IdP-signed id_token presented directly. Unverified-email tokens are
  rejected at the gateway boundary. A client that sends RFC 8707
  `resource` (the PRM `resource`, `<gateway>/mcp`) on the authorize,
  device or token request gets a token with that `aud`, valid at that
  gateway only; an unknown resource is `invalid_target`. A client that
  sends none gets a token valid at every gateway. A device code is
  collected once: the poll after the tokens were handed out answers
  `expired_token`.
- **Refresh tokens rotate** for public clients (device flow, MCP hosts):
  every refresh answers a new `refresh_token`, and the client must keep
  it, as RFC 6749 §6 requires. A confidential web client authenticates
  on every refresh and keeps its token. A replaced token still works for
  one minute, for concurrent refreshes and retries.
  After that, presenting it is reuse and revokes the whole login, so
  every copy must log in again. A user keeps at most
  `server.maxSessionsPerUser` logins (default 20); a new login past
  that revokes the oldest.
- **OAuth metadata**: standard discovery via RFC 9728
  (`/.well-known/oauth-protected-resource`, bare and path-inserted
  `/mcp` forms, on the gateway listener) and RFC 8414
  (`/.well-known/oauth-authorization-server`, on the management
  listener; §3.3 requires the issuer's own origin). An
  unauthenticated request to `/mcp` receives `401 +
  WWW-Authenticate: Bearer
  resource_metadata="…oauth-protected-resource"` per RFC 6750 + RFC
  9728, so a fresh client knows where to bootstrap.

## Identity + access model

The broker derives identity from the **canonical verified email**
extracted from the bearer (`email` claim, trimmed + lowercased,
`email_verified=true` required). This is the same identity dimension
the broker's `/me/install`, `AllowConfig`, and audit logs already use:
one identity per broker, no cross-surface drift.

The broker does **not** mint per-user tokens. World access is gated as
follows:

- **Reads** (`mark_fetch`, `mark_list`, `mark_versions`, catalog lookups, and the
  federation reads) dispatch with an empty bearer. The world's
  `tokens.toml` grants no `read` operation to any token, so reads are
  open to any SSO-authenticated identity.
- **Writes** (`mark_publish`, `mark_append`, `mark_archive`, and the
  federation writes) dispatch with no token. SSO is the org gate;
  `WorldConfig.Allow` is the per-world writer allowlist enforced at
  the broker before dispatch, and the world served in this process
  grants publish on `writeScope.paths` to that identity. A world served
  elsewhere (`local: false`) refuses the write. Nothing is minted or cached.

## URL form

Every tool that addresses one world uses the URL shape:

```text
mark://{worldName}/{path}
```

`{worldName}` is the logical name from the broker's `worlds[]` config
(typically the Kubernetes namespace / Service name). The broker
resolves the name to a cluster-internal address using
`worlds[].internalAddress` if set, otherwise the standard Service-DNS
convention `<name>.<namespace>.svc.cluster.local:6309`. The agent
addresses tools only by logical world name; internal addresses are not
accepted as tool authorities. The broker-only `mark_worlds` discovery
response deliberately exposes each internal topology address to authenticated
identities so graph consumers can join host-keyed edges to logical worlds.

Path traversal, query strings, and fragments are rejected by the
gateway parser (strict shape, clear errors). The link crawl behind
`mark_explore` is lenient about `?query` and `#fragment` on outbound
links it discovers in document bodies, because real-world markdown
embeds them; that leniency is crawl-scoped only, never the parser
for caller-supplied URLs.

## Resource subscriptions

WATCH reaches MCP clients as resource subscriptions (SPEC §6.8.1; ADR
0047 on the soul). The gateway advertises `resources.subscribe`; the
contract is the WATCH verb's: hints, not content, with cursors.

- **Subscribe** with a protocol 2026-07-28 `subscriptions/listen` whose
  `notifications.resourceSubscriptions` lists URIs: `mark://{worldName}/{path}`
  watches a document, a path ending in `/` its subtree, `mark://{worldName}/`
  the world. The listen's response stream is the subscription and carries
  one bearer. At most 64 URIs per listen and 256 open subscriptions per
  identity per replica (`rate-limited` above). Only worlds served in this
  process can be watched. `resources/subscribe` (2025-11-25 and earlier)
  is refused with `bad-request: resource subscriptions need protocol
  2026-07-28 subscriptions/listen`.
- **Request `_meta`**: `demarkus.io/since`, an object from subscribed URI
  to the last cursor processed; `demarkus.io/coalesce: "path"`.
- **Admission** is a read of each URI by the bearer's identity, before
  anything attaches; a listen is admitted whole or refused whole. A
  refusal is a JSON-RPC error whose message starts with the SPEC §7
  status (`not-found: world "x"`).
- **Events**: `notifications/resources/updated` with `uri` the changed
  document and `_meta` keys `demarkus.io/subscription` (the subscribed
  URI), `demarkus.io/cursor`, `path`, `version`, `op`, and when known
  `hash`, `agent`, `user`, plus `io.modelcontextprotocol/subscriptionId`.
  Events are filtered as reads: a read-protected path never notifies.
- **Control**: on the subscribed URI, `demarkus.io/resync: true` with the
  cursor to continue from (rebuild what you derived; the subscription
  stays open), or `demarkus.io/status` (`unauthorized`, `not-permitted`,
  `closing`) with the last delivered cursor, which ends it.
- **Lifetime**: until the stream ends, the gateway drains, or the bearer
  expires: then `status: unauthorized`, and the stream closes 30 s later.
  Renew with a new listen under a fresh bearer and `since`, then close the
  old one; overlap repeats, never skips. Cursors resume on any replica.
  No heartbeats: liveness is the transport's.
- **Go clients**: `client/mcpwatch` renews, resumes and reads like a
  `fetch.Watch`.

## Call log

Every call to a served tool, on the knowledge and memory gateways, logs one
line when it ends:

```json
{"level":"INFO","msg":"tool call","tool":"mark_fetch","client":"claude-code","outcome":"ok"}
```

`client` is the name the MCP client reports, `unknown` without a usable one.
`outcome` is the first word of the result's `status:` line (`ok`, `created`,
`applied`, `not-found`, `not-permitted`), `ok` for a result without one, and
`error` for a call that failed or was refused before it reached a world. Arguments,
documents, worlds and the caller's identity are never in it.

## Tools

All but `mark_worlds` and `mark_presence` have semantic parity with the
local `client/cmd/demarkus-mcp` stdio server. Both surfaces render tool text
through one package, `client/mcpfmt`, so their output is byte-identical
by construction; `mark_lookup` takes `verbose: true`
for full tag lists per row.

### Read

#### `mark_worlds`

List every world the authenticated identity may read, including each
world's logical name, public URL, internal topology address, and
whether the identity may also write it. This is broker-only and takes
no parameters. The knowledge broker heads the list with `system:
<host>`, its hostname: the identity a soul's back-stamp records as
`promoted-via`, the same on every host. A memory tenant's listing has
none, since it is no promote destination.

#### `mark_presence`

List the people who used the knowledge gateway lately, one row each:
`user` (the verified email, as write history shows it), `clients` (the
MCP client names seen for them, such as an agent or `demarkus-library`)
and `seen` (UTC). Broker-only, no parameters, not served by the memory
gateway. The caller always has a row. `clients` holds at most a
person's eight most recently seen.

The `window:` line gives how long a person stays listed after a
request: `server.idTokenTTL` plus 5 minutes (20 minutes by default), so
an idle session, which makes one request per bearer, stays listed.

Clients report their own names. The gateway keeps ASCII letters,
digits, spaces and `._/-` for display. `unknown` means the name was
unavailable. Replicas share recent activity over the peer port on a
best-effort basis, usually within a second.

For clients that initialize a session, the gateway includes the
client name in the opaque `Mcp-Session-Id` so any replica can label
a write. Return the entire header unchanged. Names over 128 bytes
or containing control characters stay on the original replica.
Use `user` for authorship and `agent` for the self-reported client.

For the first rolling upgrade, set `DEMARKUS_MCP_PLAIN_SESSION_IDS=1`
on the new replicas through Helm's `extraEnv` (`knowledge.extraEnv`
in the umbrella chart). They read both formats and issue IDs older
replicas accept. Remove the setting after every replica has upgraded.
Reconnect clients to get IDs that carry their names across replicas.
Older IDs still work but can produce `unknown` on another replica.
If a rollback returns HTTP 404, initialize a fresh session.

#### `mark_fetch`

Fetch a document. Returns `status` (`ok` | `not-found` | `archived` |
`unauthorized`), `version`, `modified`, `etag`, `content-hash`, and
the markdown `body`. Identical wire shape to direct-QUIC `FETCH`.

A document whose `rel-based-on` pins a same-world document at a version
gets a `drift:` line, the unchanged notice included: each source past
its pin (`/adr/a.md is at v5, past the pinned v3`) or no longer live,
then `may be stale`; sources it could not read and sources past the
five-read limit are counted. Nothing is stored; pins on other worlds,
repositories and the web are not read.

A document that others in its world declare a relation to gets a
`linked-from:` line, on sections, outlines and the unchanged notice too:
`/adr/0002.md (amends), /plans/x.md (implements); 4 more in mark_explore`.
Up to three documents are named with up to three relations each, first
`supersedes`, `superseded-by`, `amends`, `depends-on`, `implements` and
`derived-from`, chosen among the 100 most important. Plain links do not
count here; `mark_explore` lists them. No line means none, or that the
world did not answer; a lookup waits one second in all.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/{path}`; `mark://{worldName}/<dir>/.context` reads a session primer instead: the directory's `index.md`, its three newest journal entries, the roadmap when present and the plans listing (names from the world's template layout), each body capped, with a Coverage section for what could not be read; a directory whose `index.md` is absent or archived answers one `status: new` or `status: archived` line instead. The same path works as an MCP resource. |

#### `mark_explore`

Orient around one document in one call: outline head, outbound links,
backlinks, and sibling documents, capped at ten rows each. Supplying any relation
query argument (`direction`, `relations`, `page_size`, or `cursor`) replaces the
backlinks section with grouped incoming/outgoing relations and source evidence.
These explicit relation queries paginate independently of other sections, and
answer for a `not-found` or `archived` document too: who still links to it.

The document's world lists its own documents that link there, whoever wrote
them, up to 1000. Links from other worlds and servers come from the graph
store, and `direction: incoming` re-reads those first. The `incoming:` line
says which source answered. When the world cannot list them within five
seconds, the graph store answers alone and may miss links.

`depth` crawls outbound links that deep before anything else is answered and
adds a `## Crawl` section: how many documents and links it found, whether it
finished, and the first ten documents that did not answer `ok`, at most 200
documents. External links are recorded, not followed. The crawl fills the
graph store that outgoing relations and links from other worlds are read from.

With a `cursor` the answer is the status and the next relations page alone:
no card, no crawl.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/{path}` |
| `direction` | string | no | `incoming`, `outgoing`, or `both` (default). |
| `relations` | string[] | no | Exact predicates; `""` selects body links; omitted selects all. |
| `page_size` | number | no | Neighbor documents per relation page, 1-100; default 10. |
| `depth` | number | no | Crawl links this deep, 1-5; omitted, nothing is crawled. |
| `cursor` | string | no | Opaque cursor from the preceding relation page. |

#### `mark_list`

List documents and subdirectories under a path. Returns one directory page as
markdown plus `complete` and, when incomplete, `next-cursor` metadata.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/{path}` |
| `include_archived` | boolean | no | Include archived entries; default false. |
| `cursor` | string | no | Opaque `next-cursor` from the preceding page. |
| `page_size` | number | no | Maximum entries in this page, 1-1000. |

#### `mark_versions`

Version history of a document. Returns `total`, `current`, hash chain
validation status, and a list of versions with timestamps.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/{path}` |

#### `mark_lookup`

Look up documents by subject against the world's catalog. Matches the
query against each document's declared tags and title and returns an
importance-ranked markdown table of matches (path, importance, title,
tags), not document bodies unless `budget` asks for them; each document
printed that way carries the `linked-from:` line of `mark_fetch`. A catalog lookup, not full-text search:
a subject never tagged or titled is not found unless `match` is
`body`, which also matches section text (SPEC §6.7). Body rows carry
`path#anchor`, the heading in the title, and a fifth `Snippet` column;
the response echoes `match: body`. When few sections hold every term,
sections holding at least half of them, and at least two, may follow, up
to 10 rows in all, and a note says which rows are partial. English
function words such as "the" and "where" do not count; a query with one
other word needs only that one. A further note names query words that
matched nothing under the scope and filter; reword or drop those. When
a world has fewer than 10 rows, a note counts its sections left out for
holding too few of the words and names up to 3 of the closest documents
without a row; fetch any that fits, search fewer words, or the catalog.
The best of them, one per document, follow in a last table headed
`Weak leads`, up to 10 rows or `limit` in all. They are not counted in
`matches`. With a `budget`, only those that fit after the printed
sections are shown; with `verbose`, none. A
world without body match answers from its catalog and the tool appends a
note saying so. Returns `matches` (the row count). Dispatched
unauthenticated like the other reads.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | no | Scope: `mark://{worldName}/` for the whole world, or a directory like `mark://{worldName}/adr/`. A bare path like `/adr/` is that directory in every readable world; omitted, everything in every readable world. A document URL is refused with a pointer to `mark_fetch` and its directory. |
| `query` | string | yes | Subject; matched against tags and titles (min 2 chars). |
| `wordings` | string[] | no | Up to 3 other ways to put `query`, each at least 2 characters; see [Several wordings](#several-wordings). Refused with the query `*`. |
| `filter` | string | no | Comma-separated `key=value`; built-ins `tag=`, `modified-after=`, `modified-before=`, `based-on=` (documents whose `rel-based-on` pins a document, directory, repository URL or GitHub tree/blob path, any version). With `based-on=` the rows gain a `Pins` column: the pins it matched. A server that predates it sends none, and a note says so. `links-to=` keeps documents that link to a document, a comma written `%2C`, and adds a `Links` column; a path matches links within a world, a `mark://` URL only links written in full, and repeating it matches either. A world that cannot answer gets a note. |
| `limit` | number | no | Max results (server default 10, cap 1000). |
| `match` | string | no | `catalog` (default) or `body`. |

##### Several wordings

With `wordings` the query and each wording are looked up separately, at
least 10 rows deep, and merged into one table of `limit` rows. Documents
are ordered by the sum of their reciprocal ranks over the answers, each
with its best section first; the documents' other sections follow. With
`match: body`, the query's first row leads when it holds every term. A
note gives the number of wordings and the rows that hold only some terms
of every wording that found them. Query words that matched nothing are
named for all wordings; the left-out note is dropped when a wording
filled 10 rows. With a `budget`, large documents print the sections
holding every word of the query, then those of each wording. A wording
whose lookup failed is named in a note and the other answers stay. Across
worlds the note names the worlds and the answer is `status: partial`; a
world counts as failed only when every wording failed there.

##### Lookup across worlds

With no world in `url` the broker performs bounded concurrent LOOKUP
calls, qualifies each path as `mark://{worldName}/{path}`, and applies
one global result limit. Without `wordings`, results are ordered by per-world rank, then
importance, world, and path; with `match: body`, rows holding every term
come first, then partial rows, and a note marks the partial ones.
Worlds that answered from their catalog, sent no `Pins` column, or lack
the directory are listed in a note. Words that matched nothing are named
only when every world reports them; sections left out are counted over
all worlds, and the 3 closest overall are named: most query words first,
then worlds that returned rows. Weak leads of all worlds share one table,
most query words first, or with `wordings` those several find. Successful matches remain available
when some worlds fail; those failures are listed in a `status: partial`
response, in a table or, for a wording that failed in some worlds, a note. If every world fails, or none has the directory, the tool
returns an error.

#### Template layout

A world's `/.well-known/demarkus/template.md` may carry a `key: value`
block the mechanics read: `journal:` and `plans:` (directories),
`roadmap:` (a document), `staging:` (directories whose content never
promotes), `promote_types:` and `promote_floor:` (what the doctor's
promotion sweep counts as shared knowledge). Absent keys keep the
defaults, which are the block the memory broker seeds. A publish of the
template with an invalid line is refused like an invalid policy; a reader
that cannot fetch the template fails (the audit, the journal route) or
notes it under Coverage (the primer).

#### `mark_doctor`

Read-only hygiene audit of one world or a directory under it: broken
and unresolved links (to other worlds too, on the knowledge gateway),
orphans, stale index entries, missing hubs,
untitled, untagged and untyped documents, ADR sequence and references,
duplicate content, hub and document shape, style, in-body frontmatter.
The audit reads every document in scope once within fixed bounds; the
report's Coverage section lists every bound hit and every failed call,
so an empty findings list is clean only when Coverage says `complete`.
A Freshness section precedes it: documents with a versioned
`rel-based-on` pin out of those expected to have one (not navigation
files or paths every policy layer exempts), pins checked out of all
(only sources in scope are read), and documents drifted with the median
and most versions behind. With `promotion: true` the summary line names
the oldest `modified` among the unpromoted candidates. A Source drift
finding names its owner: the document's `owner` metadata, else the
verified `user` behind its last write. A world that records owners also
gets the owned share of documents and the drifted ones with no owner.
An audit that cannot be trusted (scope not found, unauthorized,
inventory bound) is a tool error. The memory broker scopes it to the
caller's world.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/` or a directory under it. |
| `deep` | boolean | no | Also walk version history for metadata lost across versions (bounded). |
| `promotion` | boolean | no | Also list promotion candidates: decision records, shared types and high-importance documents not yet promoted; staging directories excluded. |

### Write

Every write tool refuses a generated graph path (`/graph.md`,
`/graph/manifest.md`, `/graph/shards/`, `/graph/worlds/`): the graph is
derived from the documents. A recursive archive skips them. The world
refuses them too (`not-permitted`).

#### `mark_publish`

Publish or update a document. The status line carries the version
delta (`created v9 (was v8)`; a first write `created v1`). A first
version of a non-hub document is linked from the nearest ancestor hub
that exists (a `hubs:` line names it); no hub, or a hub edit that
failed, is a note. Conflict-aware: on version mismatch,
the default `on_conflict: "merge"` returns a structurally-merged
candidate body (git-style conflict markers if both sides edited the
same lines) for the agent to verify, then re-call with
`expected_version` set to the candidate's `publish-at-version`. Pass
`on_conflict: "fail"` for the raw conflict envelope with no merge
attempt.

An update keeps the metadata keys it does not send and removes a key
sent with an empty value. `retention`, `content-check-override`,
`near-duplicate-override`, `agent` and `user` count for one write and
are never kept. A `note:` lists the keys kept, the tags and overrides
dropped, and a kept `title` whose heading changed. The gateway reads the
replaced version first; when it cannot, nothing is published.

`retention` permanently deletes older versions, so it needs the `prune`
permission: an email in `broker.pruners`, for memory worlds too.
Anyone else gets `not-permitted` and nothing is stored. Updates without
`retention` never need it.

Every publish is held to the style rules (one `# H1` with a summary
under it, unique status-free headings, no frontmatter fence, no em
dashes, hubs as links plus one line each, a body under the 8 KB fetch
threshold unless it is a journal). The write lands and a
`note:` line names what to fix; each finding opens with its rule id,
the table `mark://root/.well-known/demarkus/style.md` carries (the
server seeds that guide on the hub world and the doctor reports one
whose table has drifted).

The server judges the metadata under the world's
`/.well-known/demarkus/policy.md` merged over the hub world's (the
floor: the stricter strictness, the union of required axes and
fields, the intersection of `allow_tags.<axis>` lists; a policy's
`exempt:` path patterns, in token path syntax, skip only that policy's
own rules), and scans the body for secrets and personal data before any
of it. A secret refuses
the write, naming the rule and line and never the value; nothing is
removed or edited for the caller, and the refusal cannot be overridden.
Personal data follows the server's `contentCheck.pii` mode (`block` by
default, `warn` lets the write land and logs it, `off` skips the rules);
under `block`, metadata `content-check-override: <reason>` lets a
reviewed false positive land and is recorded with the version.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/{path}` |
| `body` | string | yes | Markdown content. |
| `expected_version` | number | yes | From a prior fetch. `0` to create a new document. |
| `on_conflict` | string | no | `"merge"` (default) or `"fail"`. |
| `metadata` | object | no | Publisher metadata (`tags`, `importance`, opaque keys). Keys with the `rel-` prefix declare typed relations to other documents (`rel-supersedes: /adr/0002.md`, comma-separated for multiple targets); graph crawls ingest them as typed edges. `rel-based-on` pins the sources the document was written from as permalinks (`/adr/0006.md/v5`, a GitHub commit URL); a document path or GitHub URL naming no version is an `unpinned-source` violation (any other URL is taken as the writer's permalink), and the write's notes name local document pins behind their source and up to 10 documents pinned to the one written, leaving out what the writer may not read. |

#### `mark_append`

Append content to the end of an existing document. The server
concatenates after the existing body. `expected_version` is optional:
when omitted or `0`, the broker calls VERSIONS internally to resolve
the current version (one extra round trip, invisible to the agent).

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/{path}`; with `route: "today"` a directory, `mark://{worldName}/` or a project under it. |
| `body` | string | yes | Markdown to append. |
| `expected_version` | number | no | Pass explicitly to skip the auto-resolve round trip. |
| `route` | string | no | `today`: the entry goes to `<dir><journal>/<YYYY-MM-DD>.md` (the gateway's local day; the directory from the world's template layout, `journal/` by default), created with `journal` tags, `type: Journal` and importance 0.4 when absent. An entry already present as its own block answers `status: present` without writing. The directory hub gains a link to the configured journal directory and, under a project, the root hub a link to the project; each hub failure is a `note:`, the entry stays committed. |
| `tags` | string | no | With `route: "today"`: comma-separated subjects of the entry, added to the journal's tags (widened by a republish when the day already exists). |

#### `mark_archive`

Archive a document. Archived documents return `archived` status on
FETCH; version history is preserved. With `recursive: true` the url is
a directory and every live document under it is archived in listing
order (bounded: 100 LIST calls, 500 documents; the world root is
refused), each reported with its version or its failure. After either
form the ancestor hubs (`index.md` up to the root) drop every bullet
whose links all point at what was archived; a bullet with a link
elsewhere stays. A hub that could not be edited is a `note:`, the
archive stands. A directory bullet goes only when everything under
the directory archived.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/{path}`, or a directory with its slash when recursive. |
| `recursive` | boolean | no | Archive every live document under the directory url. |

#### `mark_curate`

Bring one document into shape. Without `apply` it is a read: the
style findings on the document, the mechanical change the tool
proposes, the findings that need the agent after it, the inbound
anchored links to repoint (read from the documents `mark_explore`
would list; a `note:` says when some may be missing), a proposal hash,
then every proposed body in full. Under 8 KB the proposal is an edit in
place: a frontmatter fence lifted into metadata, em dashes replaced,
status tokens moved out of headings onto a `Status:` line, the
metadata description inserted as the missing summary. At or over
8 KB it is a split: every second-level section of weight moves
verbatim to `<path without .md>/<slug>.md` (its headings kept, so
anchors survive; it links back to the hub; tags are the parent's name,
its slug, the parent tags it mentions and every parent `axis:value`
tag; the parent's fields the effective write policy requires; the
parent's `rel-based-on` pins, a relative path pin made absolute; a
description naming the section and the parent, also its summary line),
the document keeps its path as the hub with its preamble, a `Topics`
list and its short sections, and its tags lose the non-axis ones only
a topic mentions. A section opening on a table gets no summary in the
list. What the policy still finds missing on a write is listed, as a
warning under `warn` or a refusal under `block` or `ask`; apply writes
nothing while a refusal remains. The near-duplicate gate does not
judge a topic against the document its `curated-from` names, which
holds the section until the hub lands, and notes that it did not; only
a new document, or one already naming that source, may claim it. An older server refuses the topic instead. An
unreadable policy refuses the report (`status: policy-unavailable`).

With `apply: true` and the hash a report returned, the tool recomputes
the proposal from the current head and refuses when the hash differs.
It then preflights every topic path (absent: created at version 0;
identical to the proposal: skipped; carrying `curated-from` naming
this document, from an earlier apply the hub conflict interrupted,
with its `curated-digest` still matching the body: updated at its
version; edited since, or anything else: refused before any write),
publishes the topics, then the document at the reported version with
`on_conflict: fail`. A failure names what landed; a report rerun after
it resumes.

A directory url (with its slash) runs `mark_doctor`'s audit of the
directory and proposes the fixes it can prove: bullets and inline links
to archived documents removed, unlinked ADR mentions linked, orphans
bulleted in their nearest hub, frontmatter fences lifted, dated journal
entries typed `Journal`, and a missing hub generated at `<dir>/index.md`
with the parent's bullets for it moved down. Every fix on one document
is one write at the version the audit read; a batch is at most 100
writes, created hubs first, and the report lists what is left to
judgment. Apply recomputes the plan, refuses when its hash differs,
then writes each document with `on_conflict: fail`, reporting each as
applied, conflicted, refused, or skipped when a hub it moves bullets to
did not land.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | `mark://{worldName}/{path}`, or a directory with its slash for the doctor's fixes. |
| `apply` | boolean | no | Write the proposal (default false: report only). |
| `proposal` | string | no | The hash from the report; required with `apply`. |

#### `mark_promote`

One phase of a promotion, the client-composed bridge from a personal
store to a shared world. The memory broker serves the source phases
(`stage`, `stamp`, `refresh`), the knowledge broker the target phases
(`dry_run`, `apply`); `demarkus-mcp` serves all five, since one host can
play either part. The agent distills between `stage` and `dry_run`, a
human approves between `dry_run` and `apply`. Every write is bound to
the `packet` hash the report before it returned; a changed document or
draft refuses.

- `stage` reads the source: status (`staged`, or `promoted` with its
  `promoted-via`, `promoted` and `mode` lines), whether the world's
  layout marks it as shared (`candidate:`), its metadata, the packet,
  then the body. Its `rel-based-on:` line holds the URL pins only; a
  path pin names a document in the source store alone and is counted in
  a `note:`.
- `dry_run` checks the distilled draft at `url` against the world: the
  caller's write grant (`status: not-permitted`), the world's
  `/.well-known/demarkus/policy.md` merged over the hub world's floor
  (required axes and fields and tag values outside an axis's allowed
  list as findings; an unreadable policy is `policy-unavailable`), the
  style rules, and the catalog: a body-mode lookup on the draft's title, then
  one exact lookup for each of its three longest subject tags when the
  title found nothing (a full page is `incomplete-dedup`). Candidates are the
  target path, a same-title row (both shown with their body, capped at
  4 KB) and a row sharing two subject tags; other rows are `related:`.
  `version:` is the target's current version, 0 when it does not exist.
  A draft with no `rel-based-on` gets `note: unpinned`, unless the
  policy requires the key and says so as a finding. An existing target's
  metadata is kept as `mark_publish` keeps it, `promoted-from` excepted;
  the findings and the packet cover the kept keys and a `note:` lists
  them.
- `apply` rechecks the draft against the packet and the policy, holds it
  to the style gate as `mark_publish` does, and publishes at that
  version with `on_conflict: fail`, `promoted-from` set to `source`
  when given, agent and user stamped. The knowledge broker adds
  `via: <host>`, its `system:` identity, for the stamp.
- `stamp` writes `promoted-via: <via>` and `promoted: <target>` under
  the source's H1 and widens its tags with `promoted`, at the head with
  one retry. With `stub: true` the body becomes the title, the markers
  and the summary (the description, else the opening paragraph); a stub
  refuses when the source changed since `stage`, a full stamp lands on
  the current body with a `note:`.
- `refresh` compares the source's marker with the live copy the agent
  fetched (`body`, `target` as `<url>@v<N>`): `in-sync`, `behind` (the
  live version is under the marker; nothing to write), `unpromoted`, or
  `stale` with the proposed body and a packet. A stub takes the live
  opening paragraph as its summary; a full source takes the live body.
  With the packet the body is written at the reported version, never
  retried.

| Param | Type | Required | Notes |
| --- | --- | --- | --- |
| `url` | string | yes | The source (`stage`, `stamp`, `refresh`) or the knowledge target (`dry_run`, `apply`). |
| `phase` | string | yes | `stage`, `dry_run`, `apply`, `stamp` or `refresh`; a broker lists the ones it serves. |
| `body` | string | no | `dry_run`, `apply`: the distilled draft. `refresh`: the live knowledge body. |
| `metadata` | object | no | `dry_run`, `apply`: the draft's metadata (tags, importance, type, the policy's axes). |
| `source` | string | no | `dry_run`, `apply`: the origin recorded as `promoted-from`. |
| `target` | string | no | `stamp`, `refresh`: the knowledge copy as `<url>@v<N>`. |
| `via` | string | no | `stamp`: the `via:` line `apply` returned, else the knowledge server's name; recorded as `promoted-via`. |
| `stub` | boolean | no | `stamp`: reduce the body to its title and summary (default false). |
| `packet` | string | no | `apply`, `stamp`, `refresh`: the packet hash from the report before it. |

### Graph store (ephemeral)

> **The broker's graph store is in-memory only and pod-scoped.**
> Any event that recycles the broker pod (Helm rollout, OOMKill,
> node drain or eviction, kubelet restart) drops every cached
> graph. `mark_explore` with `depth` on the relevant hubs re-populates
> it. This is a deliberate trade-off documented under
> "Ephemeral graph store" in the chart README; bucket-store-backed
> persistence is parked for the post-broker design window.
>
> To make restarts cheap (not durable), the store is **seeded on
> demand from the worlds' published graph**: any `mark_explore` call
> checks every configured world. A federated world is read from the hub first, its
> checkpoint manifest under `/graph/worlds/<world>/` and the complete,
> version-pinned shards it names; when the hub has no checkpoint, and
> for a world outside federation, the world's own `/graph/manifest.md`
> is loaded, falling back to `/graph.md` only when that manifest is
> `not-found`. Checks use the last seen etag,
> run at most once per world per 5 minutes, and merge successful loads
> into the store so cold pods answer backlinks without a crawl. Seed rows
> keyed by a configured world's internal dial address
> (as an outside publisher might key them) are translated to
> `mark://{worldName}/...` so they answer world-name queries. Locally
> crawled data always takes precedence over seeded rows, and a world
> without either graph form degrades to the unseeded behavior.

## Error envelope

The broker returns errors via the MCP tool-error envelope (`isError:
true` in the `CallToolResult`) for genuine tool failures: malformed
URL, unknown world, transport failure to the world, or failure of
every world in a `mark_lookup` across worlds.
Partial failures there return `status: partial` with the
successful matches and an explicit failure table. World-side `conflict`, `archived`, and
`not-permitted` responses are forwarded **verbatim** with `isError:
false`; they are first-class outcomes the agent acts on (re-fetch
and retry; ask the operator for more scope), not gateway errors.

A few non-obvious categories worth pinning:

- **Unverified-email id_token** → `401` from `gatewayAuth` with the
  standard RFC 6750 + RFC 9728 `WWW-Authenticate` challenge. Same
  shape as a missing or expired bearer.
- **World-side `unauthorized` or `not-permitted` on a write** → the
  world's answer, forwarded as is. Writes carry no token: the broker
  checks the world's `allow` predicate and the world honours the
  identity's grant in process, so a refusal is a refusal, never
  retried.

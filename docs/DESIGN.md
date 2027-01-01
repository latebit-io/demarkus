# Demarkus: Mark Protocol Design Document

**Project Name:** Demarkus  
**Protocol Name:** Mark Protocol  
**Version:** 0.2  
**Date:** August 26, 2026  
**Status:** Draft

## Vision

Demarkus reimagines the web around markdown as the primary content format, with privacy and security as foundational principles rather than afterthoughts. The Mark Protocol provides a lightweight, human-readable protocol for document-centric communication free from tracking, commercialization, and unnecessary complexity.

## Core Principles

1. **Privacy First**: No user tracking, minimal logging, anonymity by default
2. **Security Minded**: Encryption mandatory, capability-based auth, comprehensive audit trails
3. **Simplicity**: Human-readable protocol, minimal complexity, markdown-native
4. **Anti-Commercialization**: No ads, no tracking, no central authority
5. **Federation**: Anyone can run a server, content can be mirrored freely
6. **Quality Information**: Content should be meaningful, not generated noise

## Protocol Specification

### Transport Layer

- **Protocol**: QUIC (UDP-based, TLS 1.3 encryption built-in)
- **Port**: 6309 (default)
- **Scheme**: `mark://`
- **Encryption**: Mandatory, no plaintext fallback
- **URL Format**: `mark://example.com:6309/path/to/doc.md`

### Why QUIC?

Owning the wire protocol is what keeps demarkus infrastructure rather than a web service; QUIC is the transport because of what that protocol is heading toward:

- Realtime subscriptions: one stream per watch, many on one connection without head-of-line blocking, cancelled by stream reset, opened by the client so subscribers need no public address
- Connection migration keeps long-lived subscriptions alive across network changes
- Relay fan-out: a broker can hold one upstream subscription and serve many watchers
- One UDP 443 listener can serve both `mark` and `h3` by ALPN
- 0-RTT resumption for reads (planned, with the security constraints below)

TLS 1.3 and the absence of HTTP are not reasons on their own: TLS over TCP gives both. For plain request and response traffic the transport is rarely the bottleneck. If measurement shows no gain, a TLS over TCP binding for direct clients is the fallback.

### Request Format

Requests use document-centric verbs that align with the markdown-focused nature of the protocol. Parameters are passed via frontmatter, and versions are accessed via path structure.

**Basic Requests**:
```
FETCH /hello.md
```

```
PUBLISH /doc.md

---
auth: <raw-token>
expected-version: 42
---

# Updated Content
New text here
```

```
APPEND /article/comments.md

---
auth: <raw-token>
expected-version: 3
timestamp: 2025-02-14T10:30:00Z
parent: /article.md
---

Great article! Here's my thought...
```

```
ARCHIVE /doc.md

---
auth: <raw-token>
timestamp: 2025-02-14T10:30:00Z
reason: "Outdated information"
---
```

### Optimistic Concurrency (expected-version)

PUBLISH supports optimistic concurrency control via the `expected-version` metadata field. This prevents silent data loss from concurrent edits without requiring locks.

**Semantics**:
- **`expected-version: 0`**: Create-only. The publish succeeds only if the document does not yet exist. If another writer created it first, the server returns `conflict`.
- **`expected-version: N`** (positive): Update with version check. The publish succeeds only if the document's current version is exactly N. If the document has been modified since version N, the server returns `conflict` with the current `server-version`.
- **Omitted**: No check. The write proceeds unconditionally (last-write-wins). This preserves backward compatibility for raw protocol usage.

**Workflow**:
```
1. FETCH /doc.md          → status: ok, version: 42
2. Edit content locally
3. PUBLISH /doc.md
   ---
   auth: <token>
   expected-version: 42
   ---
   # Updated content

4a. If version still 42  → status: created, version: 43
4b. If version now 44    → status: conflict, server-version: 44
```

On conflict, the client should fetch the latest version and reapply edits. The CLI `edit` command handles this automatically by saving unsaved edits to a temp file so no work is lost.

**APPEND**: `expected-version` is **mandatory** for APPEND (must be >= 1). Since APPEND is non-idempotent (appending the same content twice produces a different result) the server cannot safely retry internally, and omitting the version check would risk silent duplication. The client must always fetch first to obtain the current version.

**Directory Operations**:
```text
LIST /docs/
---
page-size: 250
cursor: <next-cursor from prior page>
---
```

LIST is a bounded authorized keyset scan. Follow `next-cursor` until the
response declares `complete: true`; no single page is an inventory guarantee.

**Version Access** (path-based):
```
FETCH /doc.md                    # Current version
FETCH /doc.md/v41                # Specific version
VERSIONS /doc.md                 # Get version history
```

**Cache Validation** (frontmatter):
```
FETCH /doc.md

---
if-modified-since: 2025-02-14T10:30:00Z
if-none-match: "abc123"
---
```

### Response Format

Responses are markdown with mandatory YAML frontmatter:

```markdown
---
modified: 2025-02-14T10:30:00Z
etag: "abc123"
version: 42
---

# Hello World
This is a [link](other.md)
```

### Protocol Verbs

Document-centric operations that align with markdown usage:

- **FETCH**: Retrieve a document
- **PUBLISH**: Create or update a document (creates new version, supports optimistic concurrency via `expected-version`)
- **APPEND**: Add content to end of document (journals, changelogs, notes)
- **ARCHIVE**: Remove a document from active serving (preserves in version history)
- **LIST**: Get one pageable directory listing
- **VERSIONS**: Get version history for a document
- **LOOKUP**: Catalog lookup by subject over declared tags and titles, ranked by importance (SPEC §6.7)

### Path Structure & Parameters

**No Query Strings**: Unlike HTTP, Demarkus doesn't use query strings (`?key=value`). Instead, it uses path-based resource addressing and frontmatter for parameters.

**Path-Based Version Access**:

Versions are treated as resources within the document path:

```
/doc.md              # Current version (symlink to latest)
/doc.md/v42          # Specific version 42
/doc.md/v41          # Specific version 41
/doc.md/v1           # First version
```

This creates a file system-like hierarchy:
```
/docs/
  article.md         <- current version
  article.md/
    v1               <- version 1
    v2               <- version 2
    v42              <- version 42 (current)
```

**Benefits**:
- Clean, readable URLs: `mark://example.com/doc.md/v41`
- Each version is a distinct, cacheable resource
- Can link directly to specific versions in markdown: `[old version](/doc.md/v41)`
- Intuitive hierarchy: versions are "inside" the document

**Frontmatter for Parameters**:

Complex parameters go in request frontmatter:

```
FETCH /doc.md

---
if-modified-since: 2025-02-14T10:30:00Z
if-none-match: "abc123"
include-metadata: true
---
```

**Benefits**:
- Structured, typed parameters (YAML parsing)
- No URL encoding issues
- Easy to add complex nested parameters
- Consistent with markdown frontmatter convention

### Status System

**Philosophy**: Text-based, human-readable status values instead of numeric codes. Status is communicated through frontmatter, allowing rich contextual information.

**Success States**:
- `ok` - Request succeeded, content follows
- `created` - Document was created
- `not-modified` - Cached version is current (no content body)

**Client Error States**:
- `not-found` - Document doesn't exist
- `archived` - Document has been archived (version-pinned fetches still work)
- `unauthorized` - Missing or invalid auth
- `not-permitted` - Valid auth but insufficient capability
- `conflict` - Version conflict (simultaneous edits)
- `bad-request` - Malformed request
- `too-large` - Document exceeds size limit

**Server Error States**:
- `server-error` - Internal server problem
- `unavailable` - Server temporarily can't fulfill request

### Status Response Format

**Success Response**:
```markdown
---
status: ok
modified: 2025-02-14T10:30:00Z
version: 42
---

# Document content here
```

**Not Modified (Cache Valid)**:
```markdown
---
status: not-modified
cached-version-current: true
---
```

**Not Found with Suggestions**:
```markdown
---
status: not-found
path: /article.md
suggestions: ["/articles.md", "/article-2024.md"]
---

# Document Not Found

The requested document does not exist at `/article.md`.

## Did you mean:
- [/articles.md](/articles.md)
- [/article-2024.md](/article-2024.md)
```

**Unauthorized**:
```markdown
---
status: unauthorized
required-capability: write
token-fingerprint: sha256-abc...
---

# Authentication Required

Your token does not have write access to this path.

Contact the server administrator to request write permissions.
```

**Not Permitted**:
```markdown
---
status: not-permitted
---

# Not permitted

Your authentication token does not grant write access to this path.
```

**Version Conflict**:
```markdown
---
status: conflict
your-version: 41
server-version: 43
---

# Version Conflict

The document has been modified since you last fetched it.

Your version: 41
Server version: 43

Please fetch the latest version and reapply your edits.
```

**Server Error**:
```markdown
---
status: server-error
error-id: "err-2025-02-14-1234"
---

# Server Error

An internal error occurred while processing your request.

Reference ID: err-2025-02-14-1234

Please try again later or contact the server administrator if the problem persists.
```

### Benefits Over Numeric Status Codes

1. **Human-readable**: "not-found" is clearer than "404"
2. **Self-documenting**: No need to memorize numeric codes
3. **Extensible**: Add new statuses without number conflicts
4. **Contextual**: Rich error information in markdown
5. **Markdown-native**: Fits the protocol philosophy
6. **Helpful**: Error responses can include documentation, suggestions, and links

## Content Format

### Markdown Dialect

- **Base**: CommonMark specification
- **Extensions**: 
  - Tables (GFM-style)
  - Task lists
  - Footnotes
  - Strikethrough
  - Wikilinks `[[document]]` (optional)
  - Transclusion `![[document]]` (optional)

### Frontmatter

YAML frontmatter for metadata:

```markdown
---
title: Document Title
modified: 2025-02-14T10:30:00Z
version: 42
author: Fritz (optional)
signed: gpg-signature-here (optional)
acl:
  read: [public]
  write: [token-hash-abc123]
---

# Content starts here
```

### No Client-Side Execution

- **No JavaScript**: Markdown only, nothing executable
- **No embedded scripts**: Security by simplicity
- **Server-side only**: All dynamic content generated server-side

## Security Architecture

### Authentication Model: Capability-Based

**Philosophy**: Tokens grant capabilities, not identities. The server doesn't need to know who you are, only what you're allowed to do.

**Token Generation**:
```bash
# Generate a token and append to tokens file
demarkus-token generate -paths "/docs/**,/public/**" -ops write -tokens tokens.toml
# Prints raw token (give to client, shown once)
# Appends SHA-256 hash to tokens.toml
```

**Token Store** (server stores hashes, never raw tokens):
```toml
# tokens.toml
[tokens]
"sha256-a1b2c3d4..." = { paths = ["/docs/**", "/public/**"], operations = ["publish"] }
"sha256-e5f6a7b8..." = { paths = ["/**"], operations = ["read", "publish"], expires = "2026-12-31T23:59:59Z" }
```

**Token Usage** (client sends raw token, server hashes before lookup):
```markdown
PUBLISH /docs/article.md

---
auth: <raw-token>
---

# Content
```

**Timestamp Validation**:
- Prevents replay attacks
- Server accepts requests within ±5 minute window
- Each timestamp can only be used once per token

### Transport Security

**QUIC/TLS 1.3 Provides**:
- Encryption by default
- Forward secrecy
- Certificate verification
- Optional mutual TLS (client certificates)

**0-RTT Security**:
- Only allow idempotent operations (FETCH, LIST, VERSIONS) in 0-RTT packets
- Reject PUBLISH/APPEND/ARCHIVE in 0-RTT to prevent replay attacks

**Certificate Pinning** (optional):
- Clients can pin server certificates for high-security scenarios
- Stored in `~/.mark/pins.toml`

### Content Security

**Input Validation**:
- Size limits: 1MB per document (configurable)
- Validate markdown syntax
- Sanitize links (prevent injection)
- No executable content allowed

**Link Validation**:
- `mark://` URLs validated for proper format
- External schemes (`http://`, `https://`) flagged/blocked (configurable)
- Relative links resolved safely (prevent path traversal)

**Rate Limiting**:
- Per-client connection limits
- Request rate limits (configurable)
- Prevents DoS attacks

### Access Control

**Capability-Based ACL**:

Documents can specify access requirements in frontmatter:

```markdown
---
acl:
  read: [public]
  write: [sha256-token-hash]
---
```

Or via directory-level `.mark-acl` files:

```json
{
  "/docs/private.md": {
    "read": ["sha256-token-hash-1"],
    "publish": ["sha256-token-hash-1"]
  },
  "/docs/public/*": {
    "read": ["public"],
    "publish": ["sha256-token-hash-2"]
  }
}
```

### Versioning & Audit Trail

**Every write creates a new version** (immutable history). Only documents written through the protocol are served; flat files without version history are not documents: FETCH treats them as non-existent, LIST omits them, and a PUBLISH to their path replaces them.

```
content-root/
  doc.md -> versions/doc.md/v42  # symlink to current
  versions/
    doc.md/
      v1
      v2
      ...
      v42
```

**Security Audit Log** (server-side only, not public):

```json
{
  "timestamp": "2025-02-14T10:30:00Z",
  "operation": "PUBLISH",
  "path": "/doc.md",
  "version": 42,
  "auth_fingerprint": "sha256-abc...",
  "success": true,
  "size_bytes": 1234
}
```

**Note**: No IP addresses, no user agents, no identifying information beyond token fingerprint.

**Public Version History** (anyone can query):

```
VERSIONS /doc.md

---
status: ok
total: 42
current: 42
---

# Version History: /doc.md

- [v42](/doc.md/v42) - 2025-02-14T10:30:00Z (current)
- [v41](/doc.md/v41) - 2025-02-13T09:15:00Z
- [v40](/doc.md/v40) - 2025-02-12T08:00:00Z
- [v39](/doc.md/v39) - 2025-02-11T14:20:00Z
...
```

**Retrieve Specific Version**:

```
FETCH /doc.md/v41

---
status: ok
version: 41
archived: true
current-version: 42
---

# Document Content (Version 41)

This is the content as it existed at version 41.

[View current version](/doc.md) | [Version history](/doc.md)
```

**Retrieve Current Version**:

```
FETCH /doc.md

---
status: ok
version: 42
modified: 2025-02-14T10:30:00Z
---

# Document Content (Current)
```

**Optional Attribution**:

Authors can sign their work if they choose:

```markdown
---
author: Fritz
signed: -----BEGIN PGP SIGNATURE-----
  ...GPG signature...
  -----END PGP SIGNATURE-----
---

# My Document
```

This is content-level attribution, not protocol-level tracking.

## Privacy Architecture

### No User Tracking

**Server Never Collects**:
- IP addresses (beyond what QUIC requires for connection)
- User agents
- Referer headers
- Cookies or session identifiers
- Analytics or telemetry
- Behavioral data

**Minimal Logging Philosophy**:

```
2025-02-14T10:30:00Z FETCH /doc.md 200
2025-02-14T10:31:15Z PUBLISH /doc.md 201
2025-02-14T10:32:00Z APPEND /doc/comments.md 201
```

Just operation, path, status. Nothing personally identifiable.

**Security logs** (detailed) are kept separate and private, used only for debugging/security incidents.

### Client Privacy

**Client Should**:
- Not send User-Agent headers
- Not send Referer information
- Support proxy/Tor connections
- Randomize request timing if prefetching (prevent traffic analysis)
- Store tokens securely (system keychain integration)

**Client Cache Location**:

```
~/.mark/cache/
  example.com/
    hello.md
    hello.md.meta  # etag, modified time, version
```

### Anonymity by Default

**Authentication grants capability, not identity**:
- Tokens don't identify users
- Multiple people can share a token (if they want)
- No correlation between tokens and identities
- Server doesn't maintain user database

**Optional Identity**:
- Users can choose to sign content (GPG)
- Users can choose to include authorship in frontmatter
- Protocol doesn't require or track it

## Distributed Preservation & Archiving

### Every Client is a Mirror

**Git-like Properties**: Just as Git distributes repository copies to every developer, Mark Protocol distributes content to every reader. This creates powerful emergent properties:

**Automatic Preservation**:
- When you `FETCH` a document, you cache it locally
- Your cache is a complete, versioned copy
- If the origin server goes down, you still have the content
- You can re-host it from your own server

**Client Cache Structure**:
```
~/.mark/cache/
  example.com/
    article.md           # Current version (symlink)
    article.md.v42       # Versioned copy
    article.md.v41
    article.md.v40
    ...
```

### Censorship Resistance

**Content Survives Takedowns**:

1. **Publication**: Document published at `mark://news.com/investigation.md`
2. **Distribution**: Thousands of readers fetch it, thousands cache it locally
3. **Takedown**: Original server removes it (pressure, legal, commercial reasons)
4. **Preservation**: Community members re-host from their caches
5. **Discovery**: Directory sites list new mirrors
6. **Verification**: Content hash proves it's the authentic document

**Re-hosting from Cache**:

Any user can become a mirror:
```bash
# User has cached copy
~/.mark/cache/news.com/investigation.md.v42

# User runs their own server and re-hosts
mark-server --mirror news.com/investigation.md
# Now available at: mark://myserver.com/news.com/investigation.md
```

### Content Addressing & Verification

**Content hash on every FETCH**:

```
FETCH mark://example.com/article.md

# Server responds with:
---
content-hash: sha256-abc123def456...
version: 42
modified: 2025-02-14T10:30:00Z
---

# Article content
```

The client verifies the hash matches the content it received. Fetch by hash (`FETCH /sha256-...` on any server holding the content) shipped as SPEC §12 and was removed before 1.0 (ADR 0035): nothing called it, and every store paid for a world-wide index to answer it. The `/sha256-<64 hex>` paths stay reserved, so it can return as an extension.

**Benefits**:
- A mirror's copy can be checked against the origin's hash
- Content can be mirrored without central coordination
- Cryptographic proof of authenticity
- Prevents tampering

### Trust & Verification

**Signed Content**:

```markdown
---
content-hash: sha256-abc123...
signed: -----BEGIN PGP SIGNATURE-----
  iQIzBAABCAAdFiEE...
  -----END PGP SIGNATURE-----
author: Fritz <fritz@example.com>
signed-date: 2025-02-14T10:30:00Z
---

# Important Document

Content here...
```

**Verification Layers**:
1. **Content hash**: Proves document hasn't been modified since creation
2. **GPG signature**: Proves who wrote it (if you trust their public key)
3. **Timestamped versions**: Proves chronological order of edits
4. **Multiple mirrors**: Cross-verify content across servers

**Web of Trust Model**:
- Authors sign their documents with GPG keys
- Readers verify signatures against known public keys
- Build trust networks organically (like PGP web of trust)
- No central certificate authority needed
- Trust is personal and distributed

### Client Operating Modes

**Reader Mode** (default):
- Cache documents you read
- Keep for 30 days (configurable)
- Automatic cleanup of old content
- Minimal disk space usage

**Archivist Mode**:
- Keep everything forever
- Automatically fetch all versions when reading
- Preserve complete version history
- Participate in content-addressed network
- Help preserve important documents

**Mirror Mode**:
- Run your own mark server
- Serve cached content to others
- Opt-in to mirroring specific sites/domains/documents
- Become part of distributed preservation network

**Configuration** (`~/.mark/config.toml`):

```toml
[client]
mode = "archivist"  # reader, archivist, mirror
cache_retention_days = 0  # 0 = forever
max_cache_size_mb = 10000  # 10GB

[archiving]
auto_fetch_versions = true
preserve_deleted = true
mirror_network_participate = true

[mirroring]
enabled = true
serve_port = 6309
whitelist = ["example.com/*", "news.org/investigations/*"]
blacklist = []
```

### Archive Command (Future Extension)

**Explicit Archiving**:

```
ARCHIVE mark://example.com/article.md

# Client behavior:
# 1. Fetches document + all available versions
# 2. Saves permanently (not just cache)
# 3. Marks as "preserved" (never auto-delete)
# 4. Optionally registers as mirror in DHT
# 5. Can serve it from local server
```

**Response**:

```markdown
---
status: archived
versions-fetched: 42
total-size: 145KB
mirror-registered: true
---

Archived 42 versions of /article.md
Now serving at: mark://localhost:6309/article.md
```

### Community Archiving Networks

**Decentralized Preservation**:

Like how BitTorrent works for files, Mark Protocol enables distributed archiving of documents:

1. **Important document published**
2. **Community recognizes value**
3. **Many users run `ARCHIVE` command**
4. **Document preserved across dozens/hundreds of nodes**
5. **Original can disappear, content lives on**

**Discovery Mechanisms**:

- **Directory sites**: Curated lists of mirrors for important content
- **DHT/Content-addressed network**: Query by hash, get list of mirrors
- **Social**: "I'm mirroring X at mark://myserver.com/..."
- **RSS/Atom feeds**: Subscribe to mirror announcements

### Philosophical Alignment

This distributed preservation model embodies the core principles:

**Library Model, Not Platform Model**:
- Anyone can copy books (documents)
- Anyone can run a library (server)
- Knowledge wants to be free
- Preservation over profit

**Cannot Be**:
- **Taken down**: Content persists in distributed caches
- **Censored**: Re-hosting is trivial, no central point of control
- **Controlled**: No central authority decides what exists
- **Monetized**: Content is freely copyable, no DRM, no paywalls

**Emergent Properties**:
- The more important/controversial a document, the more it gets cached
- Attempted censorship often increases preservation (Streisand effect)
- Content persists proportional to its value to readers
- No single point of failure

### Version History Preservation

**Complete Historical Record**:

If original server prunes old versions:
```
Server now only has: v41, v42 (deleted v1-v40)
```

But users who read it earlier still have:
```
User A cached: v1, v2, v3, v4
User B cached: v15, v16, v17
User C cached: v38, v39, v40, v41
```

**Community Reconstruction**:
- Users can pool their cached versions
- Reconstruct complete history
- Verify via content hashes
- Re-host full version history

This limits historical revisionism: a server can delete its own old versions (with the `prune` permission), but not the copies others hold.

## Caching Strategy

### Client-Side Caching

**On first fetch**:
1. Client requests `FETCH /doc.md`
2. Server responds with document + frontmatter (modified, etag, version)
3. Client saves to `~/.mark/cache/example.com/doc.md`
4. Client saves metadata to `~/.mark/cache/example.com/doc.md.meta`

**On subsequent fetch**:
1. Client sends `FETCH /doc.md` with `If-Modified-Since` or `If-None-Match`
2. Server responds:
   - `status: not-modified` if unchanged
   - `status: ok` with new content if changed

**Request with cache validation**:

```
FETCH /doc.md

---
if-modified-since: 2025-02-14T10:30:00Z
if-none-match: "abc123"
---
```

**Cache metadata** (`doc.md.meta`):

```toml
url = "mark://example.com:6309/doc.md"
modified = "2025-02-14T10:30:00Z"
etag = "abc123"
version = 42
cached_at = "2025-02-14T10:35:00Z"
```

### Offline Browsing

**Markdown is lightweight**, so aggressive caching makes sense:

1. Client can download entire sites for offline reading
2. Client syncs on reconnection (checks modified times)
3. Conflict resolution: server version wins (or prompt user)

**Offline mode**:
- Client detects no connectivity
- Serves from cache
- Shows "Offline" indicator in TUI
- Queues writes for when online

## Federation & Decentralization

### Anyone Can Run a Server

- Reference implementation in Go (AGPL-3.0-only)
- Protocol specification is public domain (CC0)
- No central authority or registry
- No commercial control

### Content Addressing (Removed, Reserved)

Content-addressed URLs (`mark://hash/sha256-abc123def456...`) would allow mirroring without central control, censorship resistance and distributed caching. Fetch by hash was implemented and removed before 1.0 (ADR 0035); `/sha256-<64 hex>` paths stay reserved for a future extension.

### Server Discovery

**DNS-based** (standard):
```
mark://example.com:6309/doc.md
```

**Content-addressed** (reserved, see above):
```
mark://hash/sha256-...
```

A client would query a DHT or known mirrors for content.

## Protocol Extensions (Future Considerations)

### Transclusion

Include other documents inline:

```markdown
# My Document

![[other-doc.md]]

More content here.
```

Server expands transclusions before sending, or client fetches recursively.

### Live Collaboration Hints

```markdown
---
watchers: 3
last-modified: 2025-02-14T10:30:00Z
lock: none
---
```

Servers can provide hints about concurrent editing (but don't enforce).

### Subscriptions

WATCH (SPEC §6.8, ADR 0025) replaced the earlier WebSub-style `SUBSCRIBE` with a callback URL: the subscriber opens a QUIC stream and keeps it, so agents need no public address. Events are hints (path, version, hash, op); content is fetched.

## Agent-Native Protocol

Markdown is the lingua franca of AI. Training data, prompts, responses, tool outputs, and documentation are all markdown-formatted. This makes Demarkus a natural protocol for AI agent communication: agents already "think" in markdown, so no translation layer is needed.

### Why Markdown is the Agent Format

LLMs process markdown natively. Every major AI system uses markdown for:

- Training data and knowledge bases
- Prompt and response formatting
- Tool output and function results
- Documentation and specifications
- Generated content and reports

When an agent fetches a document over HTTP, it must parse HTML, strip ads, remove tracking scripts, and extract content. Over Mark Protocol, the agent receives clean, structured markdown, the format it already works in.

### Agent Interaction Model

```
Agent discovers service via mark://api.example.com/
↓
Reads markdown-based API docs natively
↓
Calls endpoints, receives markdown responses
↓
Processes without HTML parsing overhead
↓
Caches results in distributed markdown cache
```

### Advantages Over HTTP/HTML for Agents

- **No parsing complexity**: Agents already think in markdown, no HTML-to-text conversion
- **Token efficiency**: Markdown is more compact than HTML, reducing LLM context usage
- **Semantic clarity**: Headers, lists, and code blocks map directly to reasoning structures
- **Machine-readable metadata**: YAML frontmatter provides structured data alongside content
- **Cacheable knowledge**: Distributed markdown cache acts as shared agent memory
- **Privacy-first**: No cookies, no tracking, no JavaScript execution risks
- **Version control**: Git-native format enables change tracking and verification
- **Composability**: Agents can remix and recombine markdown documents
- **Validation**: Easier to verify agent-generated outputs against markdown schemas

### Use Cases

**Information Retrieval**:
```
mark://wikipedia.org/Quantum_Computing
→ Returns pure markdown, no ads, no scripts, no bloat
→ Agent parses natively, no extraction step
```

**API Documentation**:
```
mark://api.stripe.com/docs/payments
→ Markdown API specs with structured parameters
→ Agent reads, understands, and implements directly
```

**Collaborative Agent Networks**:
```
Agent A: mark://cache.network/topic/climate-data
Agent B: Reads same cached markdown
Agent C: Contributes updates via PUBLISH/APPEND
→ Distributed knowledge graph in markdown
```

**Skills and Tool Definitions**:
```
mark://tools.example.com/weather/SKILL.md
→ Agent fetches skill definition in markdown
→ Parameters, endpoints, and response formats are already structured
→ Direct execution without parsing
```

**Demarkus Hubs** (curated link directories):
```
mark://go-hub.example.com/index.md
→ Curated links to Go libraries, tutorials, and specs across many servers
→ No original content, just organized mark:// links
→ Anyone can run a hub, no central registry
→ Versioned history of how the collection evolved
→ Agents use hubs as entry points to discover the network
```

### Agent-First Features (Future)

These features would make Demarkus a first-class protocol for agent ecosystems:

- **Agent manifest discovery**: `.well-known/agent-manifest.md` describes available capabilities, rate limits, and authentication requirements
- **Markdown-based function schemas**: Tool definitions as structured markdown with typed parameters
- **Semantic versioning in frontmatter**: Agents can pin to specific API versions
- **Agent authentication**: Capability tokens scoped to agent operations
- **Rate limiting metadata**: Frontmatter communicates limits so agents self-throttle
- **Agent-to-agent document collaboration**: Agents negotiate document content before committing to the permanent record. Rather than a DRAFT verb, this can be achieved with convention: agents collaborate on a scratch path (e.g. `/drafts/proposal.md`) using PUBLISH, with auth tokens scoped to collaborators. Once agreed, the final content is PUBLISHed to the real path. The draft path retains the full negotiation history (who proposed what), ARCHIVE cleans up when done, and no new verbs or states are needed. Revisit if real agent collaboration patterns reveal gaps in this approach.

**Example: Agent-Capable Endpoint**:

```markdown
---
agent-capable: true
rate-limit: 100/hour
auth-required: api-key
---

# Weather API

## Get Current Weather

**Endpoint:** `mark://weather.api/current`

**Parameters:**
- `location` (string): City name
- `units` (string): `metric` or `imperial`

**Response Format:**
- Temperature: 5C
- Conditions: Cloudy
- Updated: 2026-02-17T00:30:00Z
```

### The Protocol Stack for Agents

```
Application Layer:  AI Skills/Tools (markdown)
Protocol Layer:     Mark Protocol (markdown transfer)
Cache Layer:        Distributed markdown cache
Transport Layer:    QUIC (Go implementation)
```

This positions Demarkus as the transport layer for AI-native communication: human-readable AND machine-readable, with no translation layer between what agents process and what the protocol delivers.

An information superhighway for both humans and agents: the same protocol, the same content format, the same caching infrastructure. Humans browse markdown documents in a TUI. Agents fetch markdown knowledge programmatically. Neither needs a different protocol or a translation step. The web bifurcated into human-facing HTML and machine-facing APIs; Demarkus unifies them.

### Versioning for Agents

Immutable versioning is particularly powerful in agent workflows:

**Knowledge Consistency**: An agent can pin to a specific version when reasoning. Fetching `mark://api.stripe.com/docs/payments/v12` guarantees the exact content it's working with. If the API docs change, the agent's cached reasoning doesn't silently break.

**Change Detection**: An agent monitoring a knowledge source can use `VERSIONS /doc.md` to detect when content changes, then fetch only the new version. This is cheaper than re-reading entire documents and re-processing them.

**Audit Trail for Agent Actions**: When agents write content, every write creates an immutable version. You can trace exactly what an agent produced, when, and what it changed. If an agent edits a document, you can always diff v41 against v42 to see exactly what it did. This is critical for trust in autonomous systems.

**Reproducible Workflows**: An agent can reference specific versions in its outputs: "Based on [API spec v12](/docs/api.md/v12), here's the implementation." Another agent or a human can verify the source hasn't changed since the recommendation was made.

**Rollback**: If an agent writes something incorrect, the previous version is still there, unless a writer with the `prune` permission deleted it. A published version is never edited in place.

**Distributed Verification**: Multiple agents reading the same versioned document from different mirrors can verify they're working with identical content. Same version number, same document. This enables trust in multi-agent networks without a central authority.

Versions give agents the same guarantees that Git gives developers: you always know what you're looking at, you can always go back, and you can always prove what changed.

## Document Graph Navigation

The web always had a graph; nobody ever let you see it. Browsers give you a viewport into one node at a time with a flat history list. Demarkus exposes the actual information space.

### Core Concept

When reading a document, the TUI can show a graph view with the current document as the center node and outbound links as edges to other documents. You navigate the graph directly (move to an adjacent node and jump to it) rather than browsing linearly. This flips the mental model from browsing pages to traversing knowledge.

### How It Works

The client crawls outbound `mark://` links from the current document (up to a configurable depth) and builds a directed graph of nodes (documents) and edges (links). Each node carries the document's title, fetch status, and link count. Each edge carries provenance: the link's label text, the source section anchor it appears under, and an occurrence count (duplicate links between the same pair aggregate into one counted edge). Publisher metadata keys with the `rel-` prefix (`rel-supersedes: /adr/0002.md`, comma-separated for multiple targets) are ingested as **typed edges**, so the graph can answer "what replaced this" rather than only "what mentions this". Edge identity is `{from, to, rel}`: a plain body link and a typed relation between the same pair are distinct edges. The crawl is concurrent and respects visited-URL tracking to avoid cycles.

### Graph Enrichment (Future)

Shipped so far: link label, source section anchor, occurrence count, and typed `rel-` edges (see above). Still open:

- **Visit history**: nodes you've read are dimmed or marked
- **Link density**: documents with many connections appear more prominent, like a PageRank signal
- **Document type hints**: frontmatter metadata drives different node shapes or colors (data doc vs narrative doc)

### Why This Matters

This is what Tim Berners-Lee originally imagined: the web as a navigable information graph. Demarkus is a browser that shows you where you are in the information space, not just what page you're on.

## Implementation Roadmap

### Phase 1: MVP (Read-Only): COMPLETE

**Server**:
- ~~Serve markdown files from directory over QUIC~~
- ~~Basic FETCH support~~
- ~~Frontmatter with modified timestamps~~
- ~~Simple logging~~

**Client (TUI)**:
- ~~Connect to `mark://` URLs~~
- ~~Render markdown with Glamour~~
- ~~Follow links~~
- ~~Navigation history (back/forward)~~
- ~~Basic caching~~
- ~~Document graph: crawl outbound links and display as a navigable node graph~~

**Bonus (not in original roadmap)**:
- ~~LIST verb for directory browsing~~
- ~~CLI client (non-TUI) with all verbs~~
- ~~MCP integration for LLM agent access~~
- ~~Docker multi-arch images~~
- ~~GoReleaser CI/CD with per-module versioning~~
- ~~Conditional fetch (if-none-match, if-modified-since)~~
- ~~SIGHUP certificate reload for zero-downtime TLS rotation~~

**Tech Stack**:
- Go with quic-go
- Bubble Tea (TUI framework)
- Glamour (markdown rendering)
- Lip Gloss (styling)

### Phase 2: Publish Operations: COMPLETE (except structured audit logging)

**Server**:
- ~~PUBLISH support~~
- ~~APPEND support~~
- ~~ARCHIVE support~~
- ~~Capability-based authentication~~
- ~~Versioning system (immutable versions with hash chain verification)~~
- Audit logging (basic console logging done, structured persistence remaining)

**Client**:
- ~~Document editing (open in $EDITOR)~~
- ~~Client-side token management~~
- ~~Conflict resolution~~

### Phase 3: Advanced Features

**Server**:
- ~~Directory indexes~~ (LIST with pagination, LOOKUP catalog)
- Content addressing: fetch by hash shipped, then left before 1.0 (ADR 0035); `/sha256-` paths stay reserved
- ~~Federation support~~ (graph derived in the knowledge server, checkpointed into the hub)

**Client**:
- Offline mode
- Bookmarks/favorites
- Tab support

### Phase 4: The Information Graph

Discovery through linking, not searching. Instead of indexing content and querying it, information becomes findable because it's connected. Servers link to each other through documents. Clients and agents traverse the graph to discover content organically, the way the web was supposed to work, but with the graph as a first-class citizen.

**The idea**: Every markdown document is a node. Every `mark://` link is a directed edge. The graph already exists implicitly in the content; Phase 4 makes it explicit, persistent, and navigable across server boundaries.

**Cross-server graph crawling**:
- The graph crawler already follows `mark://` links across servers
- Expand this into a persistent, incrementally-built graph that grows as you browse
- Client remembers the graph across sessions: your personal map of the mark:// universe
- Agents can crawl the graph programmatically to discover and index content

**The Demarkus Hub pattern**:

A demarkus hub is a server whose sole purpose is linking to content on other demarkus servers. No original content, just curated collections of `mark://` links organized by topic. Think of it as a librarian, not a library.

Anyone can run a hub. A hub for Go documentation links to `mark://go-docs.example.com/...`. A hub for security research links to papers and advisories across dozens of servers. A community hub links to everything its members find valuable. Hubs can link to other hubs, creating a navigable hierarchy of curated knowledge.

Because hubs are just demarkus servers serving markdown, they get everything for free: versioned history of how the collection evolved, capability-based auth for who can curate, immutable audit trail of every link added or removed. The agent manifest describes what the hub covers and how to navigate it.

Hubs are the entry points into the information graph:
- A hub's `index.md` is a curated map of a topic or community
- Agent manifests on hubs reference related hubs and servers → seeds for graph expansion
- Directory listings are themselves navigable graph nodes
- Hubs emerge naturally: no central registry, no approval process, just someone running a server and curating links

**Backlinks**:
- Knowing who links *to* you is as valuable as knowing what you link *to*
- Within a server: the server lists them (LOOKUP filter `links-to`), whoever wrote the link
- Across servers: a client-side index built from crawled graph data
- "What links here?" becomes a navigation primitive alongside "What does this link to?"
- Enables discovery in reverse: find related content by following inbound connections

**Graph-aware navigation**:
- TUI shows not just the tree from one document, but the broader topology you've explored
- "Related documents" derived from graph proximity, not keyword matching
- Shortest-path navigation between known documents
- Visual indication of graph density: heavily linked documents are likely important

**Why not search?**:
- Search requires a centralized index or a server-side feature; both add complexity and control points
- Graph traversal is decentralized by nature; every client builds its own view
- Linked information has context (the link text, the surrounding content, the linking document's purpose)
- Search gives you matches; the graph gives you understanding of how information relates
- The protocol already has all the primitives: FETCH reads content, LIST enumerates, links connect; no new verbs needed

> **Note:** LOOKUP (the 7th verb, 2026-05-30, issue #113) does not contradict the above: it is a per-world catalog over author-declared `tags`/`importance`, with optional body match over the sections of the same documents, needs no centralized index, and complements graph traversal. Semantic search remains out of core (an opt-in sidecar over LIST/FETCH); agents reach documents in other words by sending several wordings of a query. See SPEC.md §6.7.

**Graph as content (export, publish, share)**:
- The crawled graph is itself a markdown document: nodes as list items, edges as `mark://` links
- Export your graph and publish it to a demarkus server: `mark://my-server/graph/index.md`
- Others fetch your graph document and import it: instant topology without recrawling
- Because it's versioned, you get a history of how the network evolved over time
- Agents publish and merge graph fragments from multiple sources to build richer maps
- The same link extraction the crawler already uses can parse a graph document to reconstruct the topology
- No special format needed; it's just markdown with links, readable by humans and machines alike

**Agent discovery**:
- Agents crawl the graph to build knowledge maps of the mark:// network
- Agent manifest includes links to related servers → seeds for graph expansion
- Multi-agent collaboration: agents share and merge published graph documents to accelerate discovery
- An agent's graph becomes its understanding of what exists and how it's connected

**Implementation status** (shipped):
- `graphstore` package (`client/memory/graphstore/`): persistent graph stored at `~/.mark/graph.json` with schema versioning and atomic saves
- `CrawlAndPersist`: shared crawl path used by CLI (`demarkus graph`), TUI (`d` key), and MCP (`mark_explore` with `depth`); merges new nodes/edges into the existing store
- `mark_explore` MCP tool: asks the server for its reverse links, and the stored graph for other servers'
- TUI loads the stored graph instantly on `d`, then runs a live crawl in the background to discover new links
- Graph as content: `Store.Export()` renders the graph as publishable markdown with `mark://` links (six-column Edges table: `From | To | Rel | Label | Anchor | Count`); `ParseExport()` parses it back; CLI `demarkus graph export`
- Edge semantics: edges carry provenance (link label, source section anchor, occurrence count) and typed relations ingested from `rel-<predicate>` publisher metadata (ADR 0004)
- Agent discovery: publish the export as `/graph.md`; other agents seed their graph store from it, inheriting the topology without recrawling original servers
- Atomic graph snapshots: the knowledge server's deriver publishes version-pinned per-world shards under `/graph/worlds/<world>/`, commits the manifest last, and then updates `/graph.md`; seeders verify the complete snapshot before applying it
- Generated `/graph.md` and `/graph/` documents are never reinterpreted as authored edges or discovery links

### Later architecture decisions

Decisions made after this document's core design are recorded as ADRs in the project memory (`mark://soul.demarkus.io/index/decisions.md`). ADRs 0001 to 0027 are also archived in git at [c0ade5b7](https://github.com/latebit-io/demarkus/tree/c0ade5b7/docs/adr):

- [ADR 0006](https://github.com/latebit-io/demarkus/blob/c0ade5b7/docs/adr/0006-postgres-backend-is-an-optional-build.md): the Postgres backend is an optional build, not a dependency (superseded by ADR 0010)
- [ADR 0007](https://github.com/latebit-io/demarkus/blob/c0ade5b7/docs/adr/0007-sni-virtual-world-routing.md): TLS SNI selects a virtual Mark server, enabling one process to host many worlds
- [ADR 0008](https://github.com/latebit-io/demarkus/blob/c0ade5b7/docs/adr/0008-gcs-root-cas-storage.md): GCS world state commits through one root CAS, enabling stateless multi-replica serving (commit point replaced by ADR 0036)
- [ADR 0010](https://github.com/latebit-io/demarkus/blob/c0ade5b7/docs/adr/0010-remove-postgres-backend.md): the Postgres backend is removed; the knowledge server owns shared multi-writer state
- ADR 0036 (`mark://soul.demarkus.io/adr/0036-bucket-store-commit-log.md`): the bucket store commits through create-only log slots with group commit, lifting the one-write-per-second head limit

## Security Considerations

### Threat Model

**What we protect against**:
- Unauthorized access (capability-based auth)
- Data tampering (versioning, signatures)
- Traffic interception (QUIC encryption)
- Replay attacks (timestamp validation)
- DoS attacks (rate limiting, size limits)
- Privacy invasion (minimal logging, no tracking)

**What we don't protect against**:
- Compromised server (trust your server operator)
- Compromised client (malware can steal tokens)
- Network-level blocking (not designed for censorship resistance yet)

### Token Security

**Best Practices**:
- Tokens stored in system keychain (not plain files)
- Tokens are long, random, high-entropy
- Tokens can be scoped to specific paths/operations
- Tokens can expire
- Tokens can be revoked server-side

**Token Generation**:
```bash
# Generate a token and append to the server's tokens file
demarkus-token generate -paths "/**" -ops write -tokens tokens.toml
# Prints raw token once; server stores only the SHA-256 hash
```

### Encryption at Rest

**Server-side**:
- Document storage: server's responsibility (filesystem encryption recommended; a database-backed store should encrypt the database connection, e.g. `sslmode=require`, and use database-level encryption at rest)
- Audit logs: should be encrypted
- Tokens: stored as hashes, not plaintext

**Client-side**:
- Cache: can be encrypted (optional)
- Tokens: stored in system keychain

## Anti-Commercialization Measures

### Protocol Design Decisions

1. **No tracking hooks**: Protocol doesn't support analytics, pixels, or telemetry
2. **No ad injection points**: Pure markdown content, no embedded ads
3. **Clean URLs**: No tracking parameters (`?utm_source=...`)
4. **Content-first**: No bandwidth wasted on tracking scripts
5. **Open specification**: Public domain, anyone can implement

### Licensing Strategy

**Protocol Specification**: CC0 (public domain)
**Reference Implementation**: AGPL-3.0-only
**Explicitly prohibit**: Commercial control or proprietary extensions to protocol

### Governance

- Community-driven specification
- No single company or entity controls protocol
- Changes proposed via open process (similar to RFCs)
- Multiple independent implementations encouraged

## Open Questions

1. **Binary content**: How to handle images, videos, PDFs?
   - Embed as base64 in markdown?
   - Separate binary protocol extension?
   - Reference external URLs?

2. **Real-time collaboration**: Should protocol support it?
   - Operational transforms?
   - CRDTs?
   - Simple last-write-wins with conflict flags?

3. **Mobile clients**: How to handle on iOS/Android?
   - Native apps?
   - Web-based client (ironic)?
   - Terminal emulator?

4. **Discoverability**: ~~How do users find mark:// sites?~~ → Answered by Phase 4: The Information Graph. Discovery through linked documents, hub pages, agent manifests, and cross-server graph traversal. No centralized search needed.

5. **Backwards compatibility**: Should there be a mark-to-HTTP gateway?
   - For accessibility?
   - Or keep it separate?

## Success Metrics

**How do we know if this succeeds?**

1. Multiple independent implementations exist
2. Active community of server operators
3. Privacy-conscious users adopt it
4. No commercial capture or advertising
5. Protocol stays simple and focused

**Not success metrics**:
- Total users (bigger isn't always better)
- Commercial adoption
- Venture funding
- "Web scale" anything

## References & Inspiration

- **Gopher Protocol**: Simple, document-centric
- **Gemini Protocol**: Privacy-focused, minimal
- **IPFS**: Content addressing, decentralization
- **ActivityPub**: Federation
- **HTTP/3 (QUIC)**: Modern transport
- **Markdown**: Human-readable, simple

## Contributing

This is a draft design document for the Demarkus project. Feedback, critiques, and suggestions welcome.

**Project Name**: Demarkus  
**Protocol Name**: Mark Protocol  
**Contact**: [To be determined]  
**Repository**: [To be determined]  
**License**: This document is CC0 (public domain)

---

*"The web we want, not the web we got."* - Demarkus Project

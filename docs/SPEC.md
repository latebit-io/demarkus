# The Mark Protocol Specification

**Version**: 1.0 Draft  
**Date**: 2026-02-17  
**Status**: Working Draft  
**Project**: Demarkus

## Abstract

The Mark Protocol is an application-layer protocol for the transfer of markdown documents over QUIC. It provides a document-centric, privacy-first alternative to HTTP, designed around immutable versioning, human-readable wire formats, and mandatory encryption. The protocol uses text-based verbs and status values, YAML frontmatter for metadata, and a SHA-256 hash chain for version integrity verification.

## Status of This Document

This is a working draft specification for the Mark Protocol version 1.0. It documents the normative behaviour of the protocol as currently defined. Features described in the project design document (DESIGN.md) that are not yet specified here are considered future extensions and are not part of this specification. The federation graph snapshot format is specified in Section 12; server-to-server sync remains a future extension.

## 1. Terminology

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT", "SHOULD", "SHOULD NOT", "RECOMMENDED", "MAY", and "OPTIONAL" in this document are to be interpreted as described in RFC 2119.

Additional terms:

- **Document**: A markdown file served by a Mark Protocol server.
- **Frontmatter**: A YAML metadata block delimited by `---` lines.
- **Version**: An immutable snapshot of a document's content at a point in time.
- **Current version**: The most recent version of a document.
- **Hash chain**: A sequence of cryptographic hashes linking each version to its predecessor.
- **Authority**: The URI component that identifies a logical Mark server and optionally includes a non-default port.
- **Dial address**: The network endpoint to which a client opens a QUIC connection. It need not equal the authority.
- **TLS server name**: The DNS name sent through TLS SNI and verified against the server certificate. It need not equal the dial address.

## 2. Protocol Overview

### 2.1. Scheme

The Mark Protocol uses the URI scheme `mark`. A conforming URI has the form:

```text
mark://host[:port]/path
```

If the port is omitted, the default port 6309 is assumed.

The authority identifies the logical Mark server. It MAY resolve directly to that server or route to a shared network endpoint hosting several logical servers. A Mark URI MUST NOT contain user information.

### 2.2. Transport

The Mark Protocol wire runs exclusively over QUIC (RFC 9000). There is no plaintext fallback. TLS 1.3 is mandatory. A gateway MAY present the same contract to MCP clients over MCP Streamable HTTP; that is a binding of the contract, not of this wire, and §6.8.1 defines it for WATCH.

### 2.3. Content Format

All document content is markdown (CommonMark). Metadata is encoded as YAML frontmatter. There is no support for executable content; no scripts, no embedded code execution, no client-side dynamic behaviour.

## 3. Transport Layer

### 3.1. QUIC

A Mark Protocol server MUST accept QUIC connections. A Mark Protocol client MUST connect using QUIC.

Each request-response exchange takes place on a single bidirectional QUIC stream. The client opens a stream, writes the complete request, signals the end of writing, and reads the complete response until the stream is closed by the server.

### 3.2. Port

The default port for Mark Protocol servers is **6309** (UDP). Servers MAY listen on alternative ports. Clients MUST support specifying a non-default port in the URI. UDP 443 is the conventional alternative for a bearer listener (§11.8), since networks that block other UDP ports usually pass QUIC there.

### 3.3. TLS

All Mark Protocol connections MUST use TLS 1.3 or later. Servers MUST NOT accept unencrypted connections. Clients MUST NOT send requests over unencrypted connections.

Servers SHOULD use certificates issued by a trusted certificate authority for production deployments. Servers MAY use self-signed certificates for development purposes.

### 3.4. Authority and TLS server-name binding

For a DNS authority, an explicitly configured `Endpoint.ServerName` takes precedence as the TLS server name; otherwise the client MUST use the authority hostname without its port. The client MUST send the selected TLS server name as the Server Name Indication (SNI) value and MUST verify the server certificate for that name. An explicit dial-address override affects connection dialing only; it MUST NOT replace the selected TLS server name, the Mark authority in URLs, or the authority used to interpret responses.

A server that hosts multiple logical Mark servers on one listener MUST select exactly one server by SNI during the TLS handshake. It MUST reject an absent or unknown SNI value and MUST NOT route either value to a default server. The selected logical server MUST remain fixed for the lifetime of the QUIC connection, including every stream opened on that connection.

Multiplexed servers MUST use canonical lowercase ASCII DNS names in their routing configuration. They MUST reject wildcard, trailing-dot, port-bearing, Unicode, and IP-literal routing names. Servers that do not use SNI for routing MAY continue to accept IP authorities and absent SNI for development or single-server deployments.

TLS and QUIC load balancers in front of an SNI-routed Mark server MUST operate at layer 4 and preserve the client TLS handshake.

### 3.5. ALPN

The Application-Layer Protocol Negotiation (ALPN) identifier for the Mark Protocol is:

```text
mark
```

Servers MUST include `"mark"` in their TLS ALPN extension. Clients MUST request `"mark"` in the ALPN negotiation. A listener that also serves another protocol over QUIC (for example `h3`) selects the protocol per connection by the negotiated ALPN value.

## 4. Request Format

### 4.1. Structure

A request consists of a request line, optional frontmatter, and an optional body:

```text
VERB /path\n
[---\n
key: value\n
...\n
---\n]
[body]
```

The request line is a single text line terminated by a newline character (`\n`, not `\r\n`). It consists of a verb and a path separated by a single space character.

### 4.2. Request Line

The request line MUST have the form:

```text
VERB /path\n
```

- The verb MUST be a known protocol verb (see Section 6).
- The path MUST begin with `/`.
- The path MUST NOT contain null bytes (`\0`), control characters (codepoints below 32 except horizontal tab `\t`), or the DEL character (codepoint 127).
- The maximum length of the request line is **4096 bytes**.

### 4.3. Request Metadata (Frontmatter)

If the line immediately following the request line is exactly `---`, the request includes metadata. Metadata lines follow until a closing `---` line is encountered. The content between the delimiters is parsed as YAML into a flat key-value map where all values are strings.

```text
---\n
key1: value1\n
key2: value2\n
---\n
```

- Metadata is OPTIONAL for all verbs.
- The maximum size of the metadata block (excluding delimiters) is **65536 bytes** (64 KB).
- Servers MUST reject requests whose metadata exceeds this limit.

### 4.4. Request Body

Everything after the metadata closing delimiter (or after the request line if no metadata is present) constitutes the request body.

- The body is OPTIONAL for all verbs.
- For PUBLISH requests, the body contains the document content.
- For PUBLISH and APPEND, the body MUST be valid UTF-8. A document is markdown text (§2.3); the server MUST reject a non-UTF-8 body with `bad-request` and MUST NOT store it.
- For PUBLISH and APPEND, the body MUST NOT carry hidden text: C0 controls other than tab, line feed and a carriage return before a line feed; DEL; C1 controls; bidi embeddings, overrides and isolates (U+202A to U+202E, U+2066 to U+2069); the deprecated format controls U+206A to U+206F; U+2028, U+2029; interlinear annotations (U+FFF9 to U+FFFB); tag characters (U+E0000 to U+E007F) outside an emoji tag sequence; or a run of two or more zero-width and variation-selector characters, other than one variation selector followed by a zero-width joiner. A reader cannot see these, while a terminal or a language model acts on them. The server MUST reject such a body with `bad-request`, naming the code point, line and column, and MUST NOT store it. The rule applies to request bytes only; versions stored before it remain readable, and clients SHOULD reveal hidden text in them as visible code-point notation before display.
- There is no protocol-level size limit on the body; servers SHOULD enforce a maximum document size (see Section 12.3).

## 5. Response Format

### 5.1. Structure

A response consists of YAML frontmatter followed by an optional markdown body:

```text
---\n
status: <status-value>\n
key: value\n
...\n
---\n
[body]
```

### 5.2. Response Frontmatter

All responses MUST include frontmatter. The frontmatter MUST include a `status` field.

All frontmatter values are strings. Implementations MUST parse frontmatter as `map[string]string` to prevent YAML type coercion of timestamps, numbers, and booleans.

Clients SHOULD ignore frontmatter keys they do not recognise, so a server can add response fields without a new protocol version; for WATCH blocks (§6.8) this is a MUST.

### 5.3. Response Body

The body is everything following the closing frontmatter delimiter. It is markdown-formatted text.

- The body MAY be empty (e.g., for `not-modified` responses).
- Error responses SHOULD include a human-readable markdown body describing the error.

### 5.4. Error Body Format

Error responses SHOULD use the following body format:

```markdown
# <Status Title>

<Human-readable error message>
```

Where the status title is the status value with the first letter capitalised and hyphens replaced with spaces (e.g., `not-found` becomes `Not found`).

## 6. Verbs

**Freshness across replicas.** A server MAY serve one world from several replicas. Every response is answered from one committed state. A write acknowledged by any replica is visible to every later FETCH and VERSIONS on every replica. LOOKUP and LIST MAY miss a write acknowledged on another replica for up to one second; the replica that acknowledged a write reflects it at once. Writes judge their preconditions (expected version, path collisions, archive state, policy) against every acknowledged write, whatever the replica.

### 6.1. FETCH

Retrieves a document.

**Request**:

```text
FETCH /path\n
```

**Conditional request metadata** (OPTIONAL):

- `if-none-match`: An ETag value from a previous response.
- `if-modified-since`: An RFC 3339 timestamp from a previous response.

Conditional metadata applies to the version selected by the request path: the current version for `/doc.md`, or the requested immutable version for `/doc.md/vN`.

**Success response** (`ok`):

```text
---
status: ok
modified: <RFC 3339 timestamp>
etag: <64-char hex SHA-256>
version: <integer>
content-hash: sha256-<64-char hex SHA-256>
---
<markdown body>
```

**Conditional response** (`not-modified`):

If the request includes `if-none-match` and it matches the selected version's ETag, or if the request includes `if-modified-since` and the selected version was not modified after that time, the server MUST respond with:

```text
---
status: not-modified
---
```

The `not-modified` response MUST NOT include a body.

When both `if-none-match` and `if-modified-since` are present, the server MUST check `if-none-match` first. If it matches, `not-modified` is returned without checking `if-modified-since`.

**Version access**:

A path of the form `/doc.md/vN` (where N is a positive integer) requests a specific version. The response includes additional metadata:

```text
---
status: ok
modified: <RFC 3339 timestamp>
version: <requested version>
current-version: <highest version number>
etag: <64-char hex SHA-256>
content-hash: sha256-<64-char hex SHA-256>
---
<markdown body>
```

**Errors**:

- `not-found`: The document does not exist.
- `server-error`: Internal error or the file exceeds the size limit.

**Special path**: `FETCH /health` is a health check endpoint. Servers MUST respond with `status: ok` and a body indicating server health.

### 6.2. LIST

Lists the contents of a directory.

**Request**:

```text
LIST /path/
---
page-size: 250
cursor: <opaque continuation cursor>
include-archived: "false"
---
```

All metadata fields are optional. `page-size` defaults to 1000 and MUST be between 1 and 1000. `cursor` MUST be copied unchanged from the preceding response for the same canonical directory and `include-archived` mode.

**Success response** (`ok`):

```text
---
status: ok
entries: <count>
complete: <true|false>
next-cursor: <opaque continuation cursor>
---
<markdown body with directory listing>
```

`entries` is the number of entries in this page after archive and read-authorization filtering. `next-cursor` MUST be present exactly when `complete` is `false` and MUST be absent when `complete` is `true`.

The body MUST be a markdown document containing a list of entries:

- Directories are listed as `- [name/](url-encoded-name/)`
- Files are listed as `- [name](url-encoded-name)`

Servers MUST exclude hidden files (names beginning with `.`) from directory listings. Servers MUST also exclude non-document files, content with no version history, which FETCH would refuse (§11.9), so a listing never names an entry that cannot be fetched.

Entries MUST be unique and ordered lexicographically by their decoded immediate child name. A client enumerates a stable authorized directory by starting without a cursor and following `next-cursor` until `complete: true`. Servers MUST apply directory folding, archive selection, and read authorization before selecting the page; a cursor MUST NOT reveal an unreadable entry.

Servers MUST impose a maximum of **1000** entries and 1 MiB of generated body per page. If either bound truncates the page, the body SHOULD end with a note indicating truncation. An incomplete page MUST contain at least one entry so its cursor advances.

A cursor is opaque, directory-scoped, and archive-mode-scoped. A malformed or mismatched cursor returns `bad-request`. Page size MAY change between requests. Pagination is a keyset scan, not a cross-request snapshot: exact-once enumeration assumes directory membership, archive state, and authorization remain stable for the duration of the scan.

**Errors**:

- `not-found`: The directory does not exist, or the path refers to a file.
- `bad-request`: Invalid page size or malformed/mismatched cursor.
- `server-error`: Internal error.

### 6.3. VERSIONS

Retrieves the version history of a document.

**Request**:

```text
VERSIONS /path\n
```

**Success response** (`ok`):

```text
---
status: ok
total: <version count>
current: <highest version number>
chain-valid: <true|false>
chain-error: <error description>
---
<markdown body with version list>
```

The body MUST list all versions from newest to oldest:

```markdown
# Version History: /path

- [v3](/path/v3) - 2026-02-17T10:00:00Z
- [v2](/path/v2) - 2026-02-16T09:00:00Z
- [v1](/path/v1) - 2026-02-15T08:00:00Z
```

**Metadata**:

- `total`: The total number of versions.
- `current`: The highest version number.
- `chain-valid`: `"true"` if the hash chain is intact; `"false"` if any link is broken.
- `chain-error`: Present only when `chain-valid` is `"false"`. Contains a human-readable description of the first broken chain link.

Only documents with version history (written through the protocol) are served. Flat files without a `versions/` directory are treated as non-existent.

**Errors**:

- `not-found`: The document does not exist or has no version history.
- `server-error`: Internal error or versioning not configured.

### 6.4. PUBLISH

Creates a new immutable version of a document. Requires authentication.

**Request**:

```text
PUBLISH /path\n
---\n
auth: <raw-token>\n
---\n
<document content>
```

The `auth` metadata field is REQUIRED. The server hashes the raw token with SHA-256 and looks up the resulting hash in its token store. The token must grant the `publish` operation on the requested path.

The request body is the document content. It is stored as-is (the server prepends its own store frontmatter; the original content is preserved verbatim).

**Document contract**: a published document is markdown text. The request path MUST end in `.md` and the body MUST be valid UTF-8 (§2.3, §4.4). The server MUST reject a path that does not end in `.md`, or a body that is not valid UTF-8 or carries hidden text (§4.4), with `bad-request` and MUST NOT create a version. This gate also applies to APPEND (§6.6).

**Success response** (`created`):

```text
---
status: created
version: <new version number>
modified: <RFC 3339 timestamp>
etag: <64-char hex SHA-256>
content-hash: sha256-<64-char hex SHA-256>
---
```

The `created` response MUST NOT include a body. `etag` and `content-hash` are those of the version written, as a FETCH of it would return them.

**Behaviour**:

- PUBLISH creates a new version unless the body is identical to the current version. The server MUST NOT modify or overwrite any existing version.
- If the body is byte-for-byte identical to the current version's content, the server MUST NOT create a new version. It MUST respond with `ok` and the current version's `version` and `modified` metadata.
- If the document does not exist, version 1 is created.
- If the document exists, the version number is incremented from the current highest version.
- A flat file (no version history) at the path is not a document (§11.9). PUBLISH treats the path as non-existent: version 1 is created and the file is replaced by the current-version pointer. Servers MUST NOT incorporate the flat file's content into version history.

**OKF type default**: when a written document declares no `type` metadata, the server assigns the default `type` (`Document`; see §14), so every stored concept document is a typed Open Knowledge Format concept by construction. This applies to both PUBLISH and APPEND (§6.6). Reserved OKF files (`index.md`, `log.md`) are exempt, as OKF defines them as navigation and history rather than concepts. A document that already declares a `type` is stored unchanged. Because the default is part of the document's metadata, it participates in duplicate detection: republishing a previously untyped document acquires the default type once, creating a single new version.

**Optimistic concurrency** (OPTIONAL):

The request MAY include an `expected-version` metadata field containing a decimal integer. If present, the server compares it to the current document version:

- If `expected-version` matches the current version, the write proceeds normally.
- If `expected-version` does not match, the server MUST return a `conflict` status with the following metadata:
  - `your-version`: The `expected-version` value the client sent.
  - `server-version`: The current version on the server.
- If `expected-version` is absent, the server writes unconditionally (no conflict detection).

**Note**: Due to the append-only version model, a conflict may be detected after a version file has been written (e.g., a concurrent writer advanced the version between the pre-check and the write). In this case the server still returns `conflict`, but the written version is preserved to maintain hash chain integrity. Since PUBLISH is idempotent (identical content produces a no-op), clients can safely retry on `conflict` by fetching the latest version and re-publishing. For non-idempotent operations like APPEND, clients MUST fetch the latest version and verify whether their append was applied before retrying (see section 6.6).

**Authentication errors**:

- `not-permitted`: No token store configured on the server (publishing disabled).
- `unauthorized`: Missing `auth` field or token not recognised.
- `not-permitted`: Token does not grant `publish` on the requested path.

**Archived documents**:

- PUBLISH with a body on an archived document MUST return `archived` and MUST NOT create a new version. The document must be unarchived first.
- PUBLISH with an empty body on an archived document MUST unarchive the document and return `ok`.
- PUBLISH with an empty body on an active document MUST return `ok` (no-op).

**Other errors**:

- `not-found`: Path validation failed (e.g., path traversal attempt).
- `bad-request`: Path does not end in `.md`, or the body is not valid UTF-8 or carries hidden text (§4.4; see Document contract above).
- `conflict`: `expected-version` does not match the current version (see optimistic concurrency above).
- `server-error`: Internal error, content exceeds size limit, or publishing not configured.

### 6.5. ARCHIVE

Marks a document as archived. Archived documents return `status: archived` on FETCH, but version history is preserved. Version-pinned fetches (e.g., `/doc.md/v3`) continue to work. Requires authentication with the `publish` capability.

**Request**:

```text
ARCHIVE /path\n
---\n
auth: <raw-token>\n
---\n
```

**Success response**:

```text
---
status: ok
---
```

**Behaviour**:

- ARCHIVE changes archive state stored separately from document versions. It MUST NOT create a version or alter any version's stored bytes, ETag, or modified time.
- FETCH on an archived document MUST return `status: archived` with no body.
- Version-pinned FETCH (e.g., `/doc.md/v3`) MUST still return the same content, ETag, and modified time regardless of current archive state.
- To unarchive a document, PUBLISH with an empty body (see section 6.4). Unarchiving changes only the separate archive state and has the same version, stored-byte, ETag, and modified-time invariants as ARCHIVE.

**Authentication errors**:

- `not-permitted`: No token store configured on the server (archiving disabled).
- `unauthorized`: Missing `auth` field or token not recognised.
- `not-permitted`: Token does not grant `publish` on the requested path.

**Other errors**:

- `not-found`: Document does not exist or path validation failed.
- `server-error`: Internal error.

### 6.6. APPEND

Appends content to the end of an existing document. Creates a new immutable version where the body is the existing content followed by a newline and the appended content. Requires authentication with the `publish` capability.

**Request**:

```text
APPEND /path\n
---\n
auth: <raw-token>\n
expected-version: <N>\n
---\n
<content to append>
```

The `auth` and `expected-version` metadata fields are REQUIRED. The `expected-version` value MUST be >= 1. The request body MUST NOT be empty.

**Success response** (`created`):

```text
---
status: created
version: <new version number>
modified: <RFC 3339 timestamp>
etag: <64-char hex SHA-256>
content-hash: sha256-<64-char hex SHA-256>
---
```

**Behaviour**:

- APPEND reads the current document, concatenates the request body after a newline separator, and writes the result as a new version.
- The document MUST already exist. APPEND does not create new documents: use PUBLISH for that.
- The combined content (existing + newline + appended) MUST NOT exceed the document size limit.
- The `expected-version` metadata field is REQUIRED for APPEND (unlike PUBLISH where it is optional). Since APPEND is non-idempotent, the server cannot safely retry internally. The value MUST be >= 1; the server MUST reject `expected-version: 0` or absent `expected-version` as a bad request.
- Conflict semantics match PUBLISH (see section 6.4). On conflict, fetch the latest version and verify whether your append was applied before retrying.
- The new version's publisher metadata is the base version's metadata with the APPEND request's metadata layered over it; a key present in both takes the request's value. The identity keys `agent` and `user` (§8.1) and `retention` are the exception: they belong to the write that carried them and are never inherited. A document therefore keeps its `tags`, `importance`, `title`, and `type` across an append, and stays in the LOOKUP catalog (§6.7). Replacing metadata wholesale, including removing a key, requires PUBLISH.
- `retention` (§9.9) is NOT inherited because pruning is destructive: it applies only to a write that declares it. An append to a document published with `retention` does not prune unless the append itself carries the key.
- The OKF type default (§6.4) applies after the merge, so an append to a non-reserved path whose base version declares no `type` stores `type: Document`, while a declared type survives.
- The merged metadata MUST satisfy whatever metadata key-count and size limits the implementation enforces (§9.4). An append whose merge breaches them is a `bad-request`.

**Authentication errors**:

- `not-permitted`: No token store configured on the server.
- `unauthorized`: Missing `auth` field or token not recognised.
- `not-permitted`: Token does not grant `publish` on the requested path.

**Other errors**:

- `bad-request`: Missing or invalid `expected-version` (must be >= 1), a non-`.md` path, a body that is not valid UTF-8 or carries hidden text (see §6.4 Document contract), or merged metadata that breaches a limit the server enforces (§9.4).
- `not-found`: Document does not exist or path validation failed.
- `archived`: Document is archived. Unarchive first via PUBLISH with empty body.
- `conflict`: `expected-version` does not match the current version. Response includes `your-version` and `server-version` metadata.
- `server-error`: Internal error, empty body, or combined content exceeds size limit.

### 6.7. LOOKUP

Looks up documents by subject and returns a compact, importance-ranked list of matches. LOOKUP is a discovery aid: a card catalog, not full-text search. In its default catalog mode it matches a subject query against each document's declared `tags` and title, never against the document body. A server MAY additionally offer body match (see **Body match** below), selected by the optional `match` request key and answered from a section index the server maintains beside its catalog. Servers SHOULD answer LOOKUP from in-memory state and MUST NOT read document bodies at query time in either mode.

LOOKUP operates over current versions only; archived documents MUST be excluded. Generated graph documents (§12.1) MUST be excluded in every mode, whatever their metadata or the scope: they are data, read by FETCH and LIST. The path in the request line is a scope: `LOOKUP /` covers the whole server, `LOOKUP /docs/` restricts to that subtree.

**Request**:

```text
LOOKUP /docs/\n
---\n
query: auth middleware\n
filter: project=broker,modified-after=2025-01-01\n
limit: 10\n
match: catalog\n
auth: <raw-token>\n
---\n
```

- `query` (REQUIRED, except under `match: similar`, where it is OPTIONAL and only names the report): the subject text. The server lowercases it and splits it on whitespace into terms. A document matches if any term matches its declared `tags` or its title. Matching is case-insensitive and term-based; the precise rule (a whole tag, a hyphenated tag without its `axis:` prefix or one part of it, a substring of the title) is implementation-defined but MUST be limited to `tags` and title. The query MUST be at least 2 characters; a missing, empty, or too-short query MUST return `bad-request`.
- `filter` (OPTIONAL): a comma-separated list of `key=value` predicates applied **before** ranking. Each predicate matches a declared metadata value by exact equality, except the built-ins `modified-after` and `modified-before`, which compare an RFC 3339 timestamp (or date) against the document's modification time, and `based-on`, which matches a document whose `rel-based-on` metadata pins the given document path or URL, at any version, or anything under it when the value is a directory, a repository URL, or a GitHub `tree` or `blob` URL, which names a path in the repository whatever its ref, and `links-to` and `relates-to` (see **Incoming links** below). A document MUST satisfy all predicates to be included, except that repeated `links-to` predicates count as one, satisfied by a link to any document they name, and so do repeated `relates-to` predicates. A malformed `filter` MUST return `bad-request`.
- `limit` (OPTIONAL): the maximum number of results. Default **10**. Servers MUST impose a hard cap (RECOMMENDED **1000**).
- `match` (OPTIONAL): `catalog` (default), `body` or `similar`. Selects catalog mode, body match, or similar match (see **Similar match** below). Any other value MUST return `bad-request`, whether or not the server implements body or similar match. A server that does not implement body match MUST accept `body` and answer in catalog mode, echoing `match: catalog`; the same holds for `similar`. A server that predates the key answers in catalog mode with no echo; a server that predates `similar` refuses it as an unknown value.
- `pins` (OPTIONAL): `true` or `false` (default). `true` adds a last column, `Pins`: the row's `rel-based-on` values as written, in written order, joined by `, `; under a `based-on` filter, only the values a `based-on` predicate matches. Any other value MUST return `bad-request`. A server that predates the key answers without the column, so a client MUST read the columns from the header row.
- `links` (OPTIONAL): `true` or `false` (default). `true` adds a last column, `Links`, saying how each row links to the documents `links-to` or `relates-to` names (see **Incoming links** below). Any other value, or `true` without either predicate, MUST return `bad-request`.
- `weak` (OPTIONAL): `true` or `false` (default). `true` asks a `match: body` answer for weak rows (see **Body match** below); every other mode ignores it. Any other value MUST return `bad-request`. A server that predates the key answers without them.
- `auth` (OPTIONAL): a token used to authorise results on read-auth-protected paths (see Read authorisation below).

**Success response** (`ok`):

```text
---
status: ok
matches: <count>
total: <count>
---
# Lookup matches for "<query>" in <scope>

| Path | Importance | Title | Tags |
|------|------------|-------|------|
| /docs/auth-middleware | 0.90 | Auth middleware design | go, auth, middleware |
| /docs/gateway | 0.50 | Gateway overview | go |
```

The body MUST be a markdown table, one row per result. Columns are the document's server-relative path, its importance, its title, and its declared tags, then any column a request key adds (`Snippet`, then `Pins`, then `Links`). The `Path` is server-relative; clients compose the full `mark://authority/path` URL from the logical authority used for the request, never from an overridden dial address. The response MUST NOT include document body content beyond `Snippet` text and link labels; clients FETCH the documents they choose. `matches` is the number of rows returned. `total` is the number of rows the request matches before `limit` and the server cap apply, so `total` greater than `matches` tells a client the table was cut. A server MUST send `total` in every `ok` LOOKUP response. A server that predates the key omits it; a client reading such a response knows only `matches`, and `matches` equal to `limit` may mean the table was cut.

When the request carries `match`, the response MUST echo the mode it answered in as `match: catalog` or `match: body`. A request without `match` is answered exactly as before this key existed, with no `match` header. Clients MUST treat a response without `match: body` as a catalog answer, whatever the request asked for. A server that implements body match MAY answer a body request in catalog mode, echoing `match: catalog`, while its section index is being built or trails the committed state the request reads; it MUST NOT echo `match: body` for an answer from a section index that misses part of that state.

**Ranking**: results are ordered by (1) the number of distinct query terms matched, then (2) descending effective importance, the declared `importance` times the status weight, then (3) descending modification time, then (4) ascending path. Importance influences ordering only among documents that already matched the query; it MUST NOT cause an unmatched document to appear in the results.

**Declared catalog metadata** (set on PUBLISH as publisher metadata):

- `tags`: a comma-separated list of subject labels, e.g. `tags: go,auth,middleware`. The match target for `query`, and available for exact membership matching via `filter`.
- `importance`: a decimal in the range [0,1] used as the ranking weight. Absent or invalid values MUST be treated as 0.5.
- `title`: an OPTIONAL one-line title shown in results and included in the `query` match target. When absent, the server SHOULD derive it from the document's first level-1 heading, falling back to the path's base name.

**Status weight**: the document's first tag of the form `status:<value>`, prefix and value compared case-insensitively, sets its weight: `accepted` or `stable` 1.0; `archived`, `superseded`, or `deprecated` 0.3; any other value, or no status tag, 0.8. `stable` and `deprecated` are OKF's `status` values; an OKF importer carries that field as this tag, since `status` is a reserved key, with `stable` or an absent field (OKF's default) as `status:accepted`. An exporter writes `draft` for a document with no status tag, since OKF would read an absent field as `stable`. A `status:archived` document is a soft archive: still matched, listed, and linked, unlike an archived document (§6.5). The tag stays an ordinary tag for `query` and `filter`, and results report declared `importance`, not effective.

**Taint cap**: a document whose metadata carries `source-trust: tainted` (value compared case-insensitively) was written after its session read untrusted content; a client hook stamps it. Its status weight MUST NOT exceed 0.8: `accepted` or `stable` on a tainted document weighs as provisional. The label only tightens ranking; its absence, or any other value, grants nothing.

`tags`, `importance`, and `title` are the publisher metadata keys LOOKUP matches and shows; `source-trust` (the taint cap above) and `classifier` (§8.1) only cap the status weight; `rel-based-on` is read by the `based-on` filter and shown by `pins`; every `rel-` key is read by the `links-to` filter and shown by `links`; all other declared metadata remains opaque and is reachable only through `filter`.

**Read authorisation**: a server that enforces per-path read authorisation MUST filter LOOKUP results so that documents the requester is not authorised to read are omitted entirely; no path, no title, no tags, and not counted in `matches` or `total`. Knowledge of a subject MUST NOT reveal the existence of protected documents.

**Body match** (`match: body`): an OPTIONAL capability. The unit of match is the section, and the contract is recall: which sections match is specified, how they are ordered is not.

- Section: a heading and its subtree, split and anchored by the same rule FETCH uses for `#anchor` (GitHub-style slug of the heading text, duplicate anchors suffixed `-1`, `-2`, ...). A parser MAY bound its work on hostile markdown by reading markup past implementation-defined limits (container nesting, link definitions in one paragraph, inline markup in one heading) as text; anchors beyond such limits can differ between implementations. A document with no headings is one section addressed by its bare path, as is any text before the first heading.
- Section text: the text under a heading before its first subheading (the heading's own content, not its subtree), so a term found in a subsection names the subsection rather than every ancestor.
- Term: `query` split on whitespace, lowercased, terms shorter than 2 characters dropped. Section text is tokenised on token boundaries after splitting on every character that is not a letter, digit, or underscore, and also as each whole whitespace-separated word with surrounding punctuation trimmed, so `path.Match` is matched by `path`, `match`, and `path.match`. A server MAY remove markup (HTML tags, link targets, fence lines, emphasis marks) from section text before tokenising it, and MAY also take each part of a word between `<` and `>` as a word, so `--dir-name=<dir>` is matched by `dir-name`. A query with no usable term matches nothing.
- Match: a document whose declared `tags` or title contain every term is one row at its bare path, the catalog answer. Otherwise a section is a row when every term appears in its section text, in its heading trail (its heading and every ancestor heading), or in the document's `tags` or title, and at least one term appears in the text or trail itself.
- Recall: every matching section of every current, non-archived document under the scope that satisfies `filter` and that the requester may read is a candidate. `limit` truncates after ordering. One row per section.
- Partial rows: when fewer than 10 rows match, a server MAY add partial rows, which MUST NOT bring the answer above 10 rows before `limit`. A partial row is a section that does not match, but for which at least half of the query's subject terms, and at least two when the query has two or more, appear in its section text, its heading trail, or the document's `tags` or title, and at least one appears in its section text or its own heading, not only in an ancestor's. Subject terms are the query's distinct terms without the function words (articles, prepositions, question words and the like) a server chooses to leave out. A query of function words alone has no partial rows. Which partial rows a server adds, and how many from one document, is implementation-defined. Every matching row MUST come before every partial row.
- `all-terms`: the number of matching rows before `limit` and the server cap, partial rows not counted. A server that adds partial rows MUST send it in every `match: body` answer; other servers MAY. The first `all-terms` rows of the table match, any row after them is partial. A client reading an answer without it MUST treat every row as matching.
- Partial note: a server MUST follow a table that holds a partial row with a line beginning `note: ` that says which rows match only some terms, so a reader that shows the body alone does not present them as matches.
- `unmatched-terms`: the subject terms that match, under the Term rule, the section text, heading trail, `tags` or title of no searched document, in query order, separated by single spaces. Searched documents are the candidates of the Recall rule, generated graph documents excepted, so a term held only by a document the requester may not read is unmatched, and the answer MUST NOT differ from one where that document does not exist. A server MAY send the field, so its absence says nothing about the terms, and MUST omit it when every term matches. When it sends it, it MUST name the same terms on a line beginning `note: ` after the table. A client that merges answers MUST NOT report a term as unmatched unless every merged answer does.
- `left-out`: the number of sections that would be partial rows if they held enough subject terms, counted over the same searched documents as `unmatched-terms` and before `limit`. A server MAY send the field, so its absence says nothing about other sections. A server MUST omit it when the count is zero, and when the answer has 10 or more rows before `limit`. When it sends it, it MUST state the count on a line beginning `note: ` after the table. A client that merges answers reports the sum.
- `left-out-closest`: documents that hold a section counted in `left-out` and have no row before `limit`, best first, as fields separated by single spaces. A field is the number of subject terms one such section of the document holds under the Partial rows rule, a `:`, and that section's location: the document path and, unless it is the bare-path section, `#` and its anchor, both percent-encoded (RFC 3986). A document appears once. Which documents a server names, how many and in what order is implementation-defined. A server MAY send the field, MUST NOT send it without `left-out`, and MUST omit it when it names none. When it sends it, it MUST name the same locations, in the same order and escaped as in the `Path` column, on the `note: ` line that states the count. A client that merges answers MAY name the closest of all of them; the term counts are comparable between answers to one query.
- Weak rows: when the request carries `weak: true` and the answer has fewer than 10 rows before `limit`, a server MAY add weak rows, which MUST NOT bring the rows before `limit` above 10 or above `limit`. A weak row is a section counted in `left-out` whose document has no row before `limit`, at most one per document. Weak rows come last, after every note, as a table with the same columns under the line `## Weak leads, holding too few of the query words`. They are not counted in `matches`, `total` or `all-terms`, and stay counted in `left-out`. Apart from them and `weak-terms`, the answer MUST be the one the request gets without `weak: true`. Which weak rows a server adds is implementation-defined.
- `weak-terms`: the number of subject terms each weak row holds under the Partial rows rule, in table order, separated by single spaces. A server MUST send it with weak rows and omit it without. The counts are comparable between answers to one query, so a client that merges answers MAY order weak rows by them.
- Ordering: importance and the status weight are a prior among matching sections, and separately among partial rows and among weak rows, and MUST NOT cause any other section to appear. Ties break by ascending path, then ascending anchor. Everything else about order is implementation-defined.
- Read authorisation: per-row filtering exactly as in catalog mode, by the document's path.

The response header echoes `match: body` and the table gains a `Snippet` column after `Tags` (before `Pins` and `Links`, when requested):

```text
| Path | Importance | Title | Tags | Snippet |
|------|------------|-------|------|---------|
| /debugging.md#quic-udp-buffer-size-warning | 0.70 | Debugging › QUIC UDP Buffer Size Warning | debugging, gotchas | quic-go tries to increase the UDP receive buffer ... |
```

`Path` is the document path followed by `#` and the section anchor; a bare-path section carries the document path alone. `Title` is the document title, a `›` separator, and the heading text; a bare-path row carries the document title alone. A server MAY cut the heading text on a UTF-8 rune boundary, and MAY give the document path alone for a section whose anchor is too long to return; it MUST NOT return a shortened anchor, which would not resolve. `Snippet` is one line of at most 240 bytes drawn from the section text with markup removed; truncation MUST fall on a UTF-8 rune boundary so the snippet is valid UTF-8. In body mode `matches` and `total` count section rows, partial rows included, weak rows not. The response MUST NOT include more of the body than the snippet and, with `links: true`, link labels.

**Incoming links** (`links-to`): an OPTIONAL capability, answered in any mode, listing the current, non-archived documents that link to a document.

- The value is a path starting with `/` or a `mark://` URL, percent-encoded as in a link, so a comma is `%2C`. A fragment or query is ignored. A value that names neither MUST return `bad-request`. A server MAY refuse a request with more `links-to` predicates than an implementation-defined number, at least 2, with `bad-request`.
- A path matches links to the server's own documents, and a URL matches links written in full. A server does not know its own logical authority, so a client that wants both sends both predicates. Paths compare exactly once resolved, a trailing slash aside: `/t/` and `/t` are one target, `/t/index.md` is another.
- A document links to the target through an inline or reference link in its body, resolved against the document's own path, or through a `rel-<predicate>` metadata value (§8.1), whose version is ignored. A link in code and an autolink do not count. A body link to the document itself counts, a relation to itself does not. A document whose stored body the server cannot read is matched by its relations alone.
- With `links: true`, each `Links` cell lists the row's links to the target, one entry for its body links and one for each predicate, separated by spaces. An entry is `<count>:<rel>:<anchor>:<label>`: how many body links, or 1 for a predicate; the predicate without `rel-`, empty for body links; and the text of one body link, one that has text if any does, with the anchor of the section holding it. Each field is percent-encoded. A server MAY shorten a long label and omit a long anchor. A client MUST ignore fields after the fourth.
- An answer to `links: true` without a `Links` column is no answer: the server predates the key, or its link index is being built or trails the committed state. A client MUST NOT read it as "nothing links here". A server that cannot answer yet MUST send an empty table without the column, and SHOULD say so in a note after it.
- Links written on other servers are not listed. A client that needs them crawls.
- `relates-to` is `links-to` for `rel-<predicate>` metadata alone: same values, same limits, same `Links` entries, body links left out. A server SHOULD answer it from its catalog, without waiting for a link index.
- A parser MAY bound its work on hostile markdown, as for sections above; links beyond such limits can differ between implementations.

**Similar match** (`match: similar`): an OPTIONAL capability over the same section index. The request body is a draft document; the answer is the current, non-archived documents under the scope that satisfy `filter` and that the draft repeats, judged by the server's near-duplicate rule (a token-overlap measure of the draft against each document's own text and each of its sections; the thresholds are implementation-defined and the same ones the server's write gate warns by). `query` is OPTIONAL and only names the report. A request without a body MUST return `bad-request`. The response echoes `match: similar` and uses the body-match table: one row per document, `Path` with `#` and the section anchor when a section of a longer document holds the draft, `Title` as in body mode, and `Snippet` the verdict with its score, `near-duplicate (<share>)` or `contained (<share>)`, never document text. Rows are ordered strongest verdict first. `limit` does not apply, and `total` equals `matches`. A draft too short to judge answers `matches: 0`. While the section index does not cover the request's snapshot, or when the server declines to judge a draft for its size or its own load, the server answers `match: catalog` with an empty table, which a client MUST treat as no answer, not as absence.

Servers that implement body match SHOULD list `lookup-match: catalog, body` (with `, similar` when they implement similar match) under a `## Capabilities` heading in their agent manifest (`/.well-known/agent-manifest.md`, §11.8). The manifest is author-published and advisory; the `match` echo on the response is the authoritative signal.

**Errors**:

- `bad-request`: Missing, empty, or too-short `query` (except under `match: similar`), a `similar` request without a body, a malformed `filter`, an invalid `limit`, or an unknown `match` value.
- `not-found`: The scope path does not exist or is not a directory, and the requester is authorised to read it.
- `server-error`: Internal error.

A valid LOOKUP over an existing scope with no matching documents MUST return `ok` with `matches: 0` and a header-only table, or with partial rows alone and `all-terms: 0` (§6.7, Body match), not `not-found`. A scope the requester is not authorised to read MUST be answered the same way whether or not it exists: `ok` with the rows under it the requester may read, so the status never tells a protected directory from a missing one.

### 6.8. WATCH

Subscribes to change hints for one document or for every document under a directory prefix. WATCH is the one verb whose response is a stream: the server keeps the QUIC stream open and writes a frontmatter block per change, so a client learns of a write within the server's latency budget instead of on its next poll. Events are hints, not content: a block names the path, the new version and its content hash, and the client FETCHes what it needs, by version path (§6.1) when it wants exactly that version.

The store holds no durable subscriber state. A watch lives exactly as long as its stream; the server MAY end it at any time with a terminal block, and the client resumes by opening a new stream with the last cursor it saw. Level 3 realtime (concurrent editing, presence, cursors) is out of scope for the store; the block format leaves room for it through the unknown-key rule below.

**Request**:

```text
WATCH /agents/me/inbox/\n
---\n
since: <cursor>\n
auth: <raw-token>\n
---\n
```

- The path is a document path (events for that document) or a directory prefix ending in `/` (events for every document under it, at any depth). `WATCH /` covers the whole server. The path need not exist: a watch on a document or prefix that does not exist yet delivers its creation.
- `since` (OPTIONAL): the cursor of the last event the client processed. Delivery resumes with the first event after it. Absent, the watch starts at the current head and delivers later changes only.
- `auth` (OPTIONAL): a token, required when the path is under read authorisation (§11.8).
- `coalesce` (OPTIONAL): `path` asks the server to deliver, of the events pending for this watch at any moment (a resume backlog, or events that queued while the client lagged), only the newest per path, in sequence order. A server MAY ignore it; any other value is `bad-request`. Absent, every event is delivered.
- `backlog` (OPTIONAL): a decimal count. Without `since`, the watch starts up to that many positions before the head, so a client that holds no cursor still receives the latest changes. The server MAY start later, as far back as it retains; how far it reaches is never a `resync`. Events the token cannot read or outside the path are omitted, so fewer may arrive. With `since`, or not a count, it is `bad-request`.

**Response**: a sequence of frontmatter blocks, each opened and closed by a `---` line, with no body between blocks. A block that carries `status` is a control block; a block without `status` is an event.

Acknowledgement, the first block of a subscribed stream:

```text
---
status: ok
cursor: <cursor>
---
```

`cursor` is the position the stream continues from: the head for a new watch, the client's `since` for a resumed one, where the backlog starts for one with `backlog`. A request that fails before subscription is answered with an ordinary response (§5) in place of the acknowledgement; a client MUST treat a first block whose status is not `ok` as the end of the stream and MAY read the remainder as the error body.

Event:

```text
---
cursor: <cursor>
path: /agents/me/inbox/01HZX.md
version: 3
hash: sha256-<64-char hex>
op: publish
agent: <agent id>
---
```

- `cursor` (REQUIRED): this event's position. A later `since` set to it resumes with the events after it.
- `path` (REQUIRED): the document's server-relative path.
- `version` (REQUIRED): the version the write created; for an archive, the current version.
- `op` (REQUIRED): `publish`, `append` or `archive`.
- `hash` (OPTIONAL): the `content-hash` (§6.1) of the version the event names.
- `agent`, `user` (OPTIONAL): the identity keys (§8.1) the write carried, when it carried them.
- `at` (OPTIONAL): when the change happened, RFC 3339 UTC in whole seconds. For `publish` and `append` it is the document's modified time. For an archive or unarchive it is the moment of the transition, or the document's last write time for one a store recorded before it dated transitions. Every replica of a store reports the same value, so clients that merge several watches order them alike.

Heartbeat, while no event is due (every 20 seconds RECOMMENDED):

```text
---
status: ok
cursor: <cursor>
---
```

A heartbeat's cursor is the latest position the client may resume from. A client that sees neither an event nor a heartbeat for three intervals SHOULD treat the stream as stalled and reopen it.

Terminal, the last block of the stream:

- `resync`: the server cannot deliver from the client's cursor: another epoch, older than the server retains, or the server fell too far behind for this subscriber. `cursor` is the head to resume from. The client MUST rebuild whatever it derived from the stream (from LIST, VERSIONS and FETCH) before resuming.
- `closing`: the server is draining. `cursor` is the last delivered position; the client resumes from it on another connection or after a delay.
- `unauthorized` or `not-permitted`: the token was revoked, expired, or no longer covers the path while the stream was open. `cursor` is the last delivered position.

`resync` MAY be the first block, in place of the acknowledgement, when `since` cannot be honoured.

**Rules**:

- One block, fences included, MUST NOT exceed **8192 bytes**. A client MUST reject a longer block as malformed and reopen the stream. Block values follow the metadata grammar (§4.3): no line breaks.
- A client MUST ignore keys it does not recognise in any block and MUST skip an event whose `op` it does not recognise, so a server or an intermediary can add keys and operations without a new verb.
- A client that cannot decode an event block SHOULD pass it when the block carries a valid `cursor` and treat it as a `resync` at that cursor, since what it announced is unknown. A block without one cannot be passed: the client reopens from its last cursor after a growing pause, never at once, and SHOULD end the watch with an error when the same block keeps arriving.
- A cursor is an opaque string of the form `<epoch>:<seq>`: the epoch is 1 to 64 characters of letters, digits, `.`, `_` and `-`; the sequence is a decimal integer without leading zeros. The server changes the epoch whenever its sequence restarts. A client uses a cursor only by passing it back; it MUST NOT infer a gap from cursor values, since events it may not read are omitted silently. A gap is signalled only by `resync`.
- Delivery is at least once and in order within an epoch. Events MUST NOT be reordered. A server MAY deliver only the latest of several consecutive changes to one path; every version remains reachable through VERSIONS.
- The write that produced an event is committed before the event is emitted, so a FETCH of the event's version succeeds unless the document was archived or pruned since.
- An event's `op` names the operation that made the change, whichever replica reports it: an append is `append`, never `publish`.
- Read authorisation (§11.8): the token MUST grant `read` on the request path at subscription, and every event MUST be checked against the token before it is sent; an event on a path the token does not cover is omitted. A server that reloads its token store MUST recheck open watches and end those no longer authorised with `unauthorized`.
- A watch occupies one QUIC stream for its lifetime. Servers SHOULD cap open watches per connection and per server below their stream limits, exempt an open watch from the per-request deadline, and count it once against rate limits at subscription.

**Errors** (as an ordinary response in place of the acknowledgement):

- `bad-request`: an invalid path or a malformed `since`. A server that predates WATCH answers every WATCH this way; a client MUST take that as the verb being unsupported and fall back to polling.
- `unauthorized`, `not-permitted`: as §11.8.
- `rate-limited`: the server's watch limit is reached.
- `server-error`: internal error.

#### 6.8.1. MCP binding

An MCP gateway MAY offer WATCH to MCP clients as resource subscriptions over MCP Streamable HTTP. This subsection defines that binding; the QUIC wire above is unchanged. The binding carries the same contract: hints, not content; cursors of the form above; at-least-once, ordered delivery; read authorisation per event. MCP clients that know nothing of demarkus see plain resource notifications and re-read the resource, which is the correct reaction.

**Resource URIs.** `mark://<world><path>`, where `<world>` is a world name the gateway routes and `<path>` follows the WATCH request path: a document path watches that document; a path ending in `/` watches every document under it at any depth; `mark://<world>/` watches the whole world. The path need not exist. A URI with a port, user information, a query or a fragment is `bad-request`.

**Subscribing.**

- Protocol version 2026-07-28 and later: a `subscriptions/listen` request whose `notifications.resourceSubscriptions` lists the URIs. The response stream of that request is the watch: every subscription in it lives exactly as long as the stream, like a WATCH stream.
- Earlier protocol versions: `resources/subscribe` with one URI, delivered on the session's standalone GET stream, and `resources/unsubscribe`. A gateway MAY support only the 2026-07-28 form; it then refuses `resources/subscribe` with an error naming the form it supports.
- The gateway advertises `resources.subscribe`.

Request `_meta` keys, all OPTIONAL:

- `demarkus.io/since`: on `subscriptions/listen`, an object mapping a subscribed URI to the cursor of the last event the client processed for it; on `resources/subscribe`, that cursor as a string. A URI without one starts at the head.
- `demarkus.io/coalesce`: `path`, with the meaning of the WATCH `coalesce` key, for every URI of the request.
- `demarkus.io/backlog`: an object mapping a subscribed URI to a count, 0 or more, with the meaning of the WATCH `backlog` key. A URI that also has `demarkus.io/since` is `bad-request`. A subscription that asks for a backlog, of 0 included, first receives an acknowledgement notification (below).

**Admission.** Each URI is admitted exactly as a read of it by the request's identity: the same authentication, organisation and tenancy checks, before any watch attaches. A request is admitted whole or refused whole. A refusal is a JSON-RPC error whose message begins with the status of §7 that applies (`bad-request`, `not-found`, `not-permitted`, `rate-limited`, `server-error`), followed by `:` and a reason.

**Events.** One `notifications/resources/updated` per event per subscription:

- `params.uri`: the changed document, `mark://<world><path>`. For a document subscription it equals the subscribed URI.
- `params._meta`: `demarkus.io/subscription` (the subscribed URI the event belongs to) and the event keys of WATCH under the same prefix: `demarkus.io/cursor`, `demarkus.io/path`, `demarkus.io/version`, `demarkus.io/op` (REQUIRED) and `demarkus.io/hash`, `demarkus.io/agent`, `demarkus.io/user`, `demarkus.io/at` (OPTIONAL). On a 2026-07-28 stream every notification also carries `io.modelcontextprotocol/subscriptionId`.

**Control notifications.** A `notifications/resources/updated` whose `params.uri` is the subscribed URI and whose `_meta` carries:

- `demarkus.io/status: ok` and `demarkus.io/cursor`: the acknowledgement, sent only to a subscription that asked for a backlog, before its first event. The cursor is the WATCH acknowledgement's, so a stream that delivers nothing still has a position to resume from. A client that never asks for a backlog never receives it.
- `demarkus.io/resync: true` and `demarkus.io/cursor`: the gateway cannot deliver this subscription's events from where it stands. The client MUST rebuild whatever it derived from this subscription before using the cursor. Unlike the WATCH terminal block, the subscription stays open and continues from that cursor.
- `demarkus.io/status` (`unauthorized`, `not-permitted` or `closing`) and `demarkus.io/cursor`, the last delivered position: the subscription has ended, with the meaning of the WATCH terminal block.

A client MUST ignore `_meta` keys it does not recognise and skip an event whose `op` it does not recognise.

**Lifetime and renewal.**

- A subscription ends when its stream ends, on `resources/unsubscribe` or session end (earlier versions), when the bearer it was admitted under expires (`status: unauthorized`), and when the gateway drains (`status: closing`).
- A gateway that ends a stream SHOULD first send each open subscription's terminal notification and keep the stream open briefly so they are delivered. A client MUST NOT depend on them: any end of a stream ends its subscriptions, and the client resumes from the cursors it consumed.
- Renewal: before the bearer expires, the client opens a new `subscriptions/listen` (or, on earlier versions, subscribes to the same URI again in its session) with a fresh bearer and `demarkus.io/since`, then closes the old stream. Overlap delivers duplicates, never gaps.
- Cursors do not depend on the gateway instance that served them; a resume may land on any instance.

**Rules.**

- Delivery is at least once and in order within a subscription. Across subscriptions there is no order; each keeps its own cursor.
- Every event is checked as a read of its path by the subscribing identity and omitted when that identity could not read it.
- The gateway MUST NOT make the store wait on a slow client. It MAY coalesce pending events per path; beyond its bound it sends `resync`.
- The binding has no heartbeat notifications. Liveness is the transport's; a client reopens its stream at least once per bearer lifetime.
- Gateways SHOULD cap subscriptions per request and per identity and answer `rate-limited` above the cap.

## 7. Status Values

Status values are text strings. There are no numeric status codes.

| Value | Meaning |
|---|---|
| `ok` | Request succeeded. Body contains the requested content. |
| `created` | Publish succeeded. A new version was created. |
| `not-modified` | Conditional request: the resource has not changed. No body. |
| `not-found` | The requested resource does not exist. |
| `archived` | The document has been archived. Version-pinned fetches still succeed. |
| `unauthorized` | Missing or invalid authentication token. |
| `not-permitted` | Valid authentication but insufficient capability for the requested operation or path. |
| `conflict` | Version conflict; `expected-version` did not match the current version. |
| `bad-request` | Malformed request, or a document that violates the content contract (non-`.md` path, non-UTF-8 body, hidden text). |
| `server-error` | The server encountered an error processing the request. |
| `rate-limited` | The server refused the request under a rate or concurrency limit; retry later. |
| `resync` | WATCH only (§6.8): the stream cannot continue from the client's cursor. Terminal; the block carries the cursor to resume from. |
| `closing` | WATCH only (§6.8): the server is draining. Terminal; the block carries the last delivered cursor. |

### 7.1. Future Status Values

The following status values are reserved for future use:

| Value | Intended meaning |
|---|---|
| `too-large` | Document exceeds the size limit. |
| `unavailable` | Server temporarily cannot fulfil the request. |

## 8. Metadata Fields

### 8.1. Request Metadata

| Field | Applicable verbs | Format | Description |
|---|---|---|---|
| `if-none-match` | FETCH | 64-char hex string | ETag from a previous response. Enables conditional fetch. |
| `if-modified-since` | FETCH | RFC 3339 timestamp | Timestamp from a previous response. Enables conditional fetch. |
| `auth` | PUBLISH, ARCHIVE, APPEND; any verb on a path under read authorisation (§11.8); every verb on a bearer listener | String | Raw authentication token. The server hashes a capability token with SHA-256 and looks up the hash in its token store; on a bearer listener it carries an identity bearer instead (§11.8). |
| `expected-version` | PUBLISH (optional), APPEND (required) | Decimal integer | Expected current version for optimistic concurrency. If present and does not match the server's current version, the server returns `conflict`. APPEND requires this field (>= 1). |
| `query` | LOOKUP | String | Subject text matched against each document's `tags` and title. REQUIRED, minimum 2 characters; OPTIONAL under `match: similar`, where the request body is the draft. |
| `filter` | LOOKUP | Comma-separated `key=value` | Predicates applied before ranking. Exact match on declared metadata, plus built-ins `modified-after` / `modified-before` / `based-on` / `links-to` / `relates-to`. |
| `limit` | LOOKUP | Decimal integer | Maximum number of results. Default 10; server-capped (RECOMMENDED 1000). |
| `match` | LOOKUP | `catalog`, `body` or `similar` | Catalog mode (default), body match or similar match (§6.7). Unknown values are `bad-request` on every server; a server without body or similar match answers those in catalog mode. |
| `pins` | LOOKUP | `true` or `false` | Add the `Pins` column: each row's `rel-based-on` values; under a `based-on` filter, only those it matches. Default false. |
| `links` | LOOKUP | `true` or `false` | Add the `Links` column: how each row links to the documents `links-to` or `relates-to` names (§6.7). Default false. |
| `weak` | LOOKUP | `true` or `false` | Body mode only: add weak rows, the best sections left out, in a table after the answer (§6.7). Default false. |
| `page-size` | LIST | Decimal integer | Maximum entries in this page. Default and hard maximum 1000. |
| `cursor` | LIST | Opaque string | Continuation from the preceding page of the same directory and archive mode. |
| `include-archived` | LIST | `true` or `false` | Include archived documents and directories containing only archived documents. Default false. |
| `since` | WATCH | Cursor (§6.8) | The last cursor the client processed; delivery resumes after it. Absent starts at the head. |
| `tags` | PUBLISH, APPEND | Comma-separated string | Subject labels for the document. Interpreted by the server: matched by LOOKUP `query` and `filter`; a `status:` tag sets the LOOKUP status weight. |
| `importance` | PUBLISH, APPEND | Decimal in [0,1] | Ranking weight used by LOOKUP. Interpreted by the server. Absent or invalid is treated as 0.5. |
| `title` | PUBLISH | String | One-line title shown in LOOKUP results and matched by `query`. Defaults to the first level-1 heading, then the path base name. |

Beyond the interpreted fields above, a PUBLISH request MAY carry additional publisher metadata as arbitrary `key: value` frontmatter lines. The server stores these opaquely and exposes them to LOOKUP `filter` predicates. Reserved store fields (§9.4) MUST be rejected. §9.4 specifies how publisher metadata is persisted, including the Open Knowledge Format field names that are stored as bare frontmatter fields.

Two publisher keys are the identity convention: `agent` names the writing software and `user` the verified person behind the write. A writing surface that knows them MAY stamp them and MUST NOT let a caller override a key it stamps. A server stores `agent` like any publisher metadata. It MUST NOT store a request's own `user`: `user` is stored only when the server itself verified the person behind the request (a bearer identity), and is then that person whatever the request carried; a write authorised by a capability token, which names nobody, stores none. Both keys describe one write: an APPEND does not inherit them from the base version (§6.6). Servers echo them on WATCH events (§6.8).

`classifier` is server-owned: a server that classifies written bodies for prompt injection MAY stamp its verdict there (`injection: <reason> (<model>)`, or `unchecked: <why>` when it could not decide), and MUST drop a writer's own value for the key before storing. A verdict never refuses a write. A LOOKUP status weight on a version stamped `injection` MUST NOT exceed 0.8, as for the taint cap.

### 8.2. Response Metadata

| Field | Applicable verbs | Format | Description |
|---|---|---|---|
| `modified` | FETCH, PUBLISH, APPEND | RFC 3339 timestamp | Document modification time (UTC, second precision). |
| `etag` | FETCH | 64-char lowercase hex | SHA-256 hash of the selected raw stored version bytes (§9.4). |
| `version` | FETCH, PUBLISH, APPEND, WATCH (event block) | Decimal integer | Version number of the returned, created, or changed document. |
| `your-version` | PUBLISH, APPEND (conflict) | Decimal integer | The `expected-version` the client sent. Present only in `conflict` responses. |
| `server-version` | PUBLISH, APPEND (conflict) | Decimal integer | The current version on the server. Present only in `conflict` responses. |
| `current-version` | FETCH (version access) | Decimal integer | Highest available version number. |
| `entries` | LIST | Decimal integer | Number of entries in this directory page. |
| `complete` | LIST | `true` or `false` | Whether this page exhausts the stable authorized directory view. |
| `next-cursor` | LIST | Opaque string | Continuation cursor. Present exactly when `complete` is `false`. |
| `total` | VERSIONS, LOOKUP | Decimal integer | VERSIONS: total number of versions. LOOKUP: rows the request matches before `limit` and the server cap; at least `matches`; rows the requester may not read are not counted. |
| `current` | VERSIONS | Decimal integer | Highest version number. |
| `chain-valid` | VERSIONS | `true` or `false` | Whether the version hash chain is intact. |
| `chain-error` | VERSIONS | String | Description of chain verification failure. Present only when `chain-valid` is `false`. |
| `content-hash` | FETCH | `sha256-` + 64-char lowercase hex | SHA-256 hash of the response body (stripped of store frontmatter), so a client can verify the body it received. |
| `matches` | LOOKUP | Decimal integer | Number of rows returned in the table body: documents in catalog mode, sections in body mode, documents the draft repeats in similar mode. |
| `match` | LOOKUP | `catalog`, `body` or `similar` | The mode the server answered in. Present exactly when the request carried `match`. |
| `all-terms` | LOOKUP | Decimal integer | Body mode only: rows holding every query term, before `limit`. Rows after them are partial (§6.7). |
| `unmatched-terms` | LOOKUP | Space-separated terms | Body mode only: query terms that match no searched document. Omitted when there are none (§6.7). |
| `left-out` | LOOKUP | Decimal integer | Body mode only: sections holding too few query terms to be a row. Omitted when there are none or the answer is full (§6.7). |
| `left-out-closest` | LOOKUP | Space-separated `terms:location` | Body mode only: documents without a row that come closest to one. Sent only with `left-out` (§6.7). |
| `weak-terms` | LOOKUP | Space-separated integers | Body mode only: query terms each weak row holds. Sent only with weak rows (§6.7). |
| `cursor` | WATCH (every block) | `<epoch>:<seq>` | Position to resume from (§6.8). |
| `path` | WATCH (event block) | Server-relative path | The changed document. |
| `op` | WATCH (event block) | `publish`, `append` or `archive` | What changed. Clients skip an unknown value. |
| `hash` | WATCH (event block) | `sha256-` + 64-char lowercase hex | `content-hash` of the version the event names. |
| `agent` | WATCH (event block) | String | The `agent` metadata the write carried. |
| `user` | WATCH (event block) | String | The `user` metadata the write carried. |

## 9. Versioning

### 9.1. Version Model

The Mark Protocol uses an append-only version model. Every document-content write creates a new version; archive and unarchive change separate operational state. Published versions are permanent and MUST NOT be modified or deleted, with one exception: a publisher-declared retention policy prunes the oldest versions of a document (§9.9). Version history is otherwise an append-only log.

Version numbers are positive integers starting at 1, monotonically increasing by 1 for each write. Retention pruning never affects version numbering.

The version model is defined over observable protocol behavior, not a storage medium. A server MAY persist versions in any store (the reference implementation ships a filesystem store and a GCS store) provided the stored version bytes (§9.4), version numbering, hash chain (§9.5), and verb semantics are preserved regardless of the persistence layer.

Archive state is store-owned operational state separate from immutable document versions. Archive and unarchive operations change that state without creating a version or modifying stored version bytes. They therefore leave version numbers, modified times, ETags, and the hash chain unchanged.

### 9.2. Path-Based Version Access

Specific versions are accessed via the path structure:

```text
/doc.md          → current version
/doc.md/v1       → version 1
/doc.md/v42      → version 42
```

The version segment MUST match the pattern `v` followed by a positive integer (no leading zeros required). `v0` is not a valid version. Paths with a version segment that does not match this pattern are treated as regular paths.

### 9.3. On-Disk Layout

This section describes the reference layout for filesystem-backed stores. A store backed by another medium (for example a relational database) is exempt from this layout but MUST persist the same stored version bytes (§9.4) and preserve the observable version model (§9.1) under its own representation.

Filesystem-backed servers SHOULD store versioned documents using the per-document subdirectory layout:

```text
root/
  doc.md              ← symlink to versions/doc.md/v<current>
  versions/
    doc.md/
      v1
      v2
      v<N>
      archive-state     ← current operational state: `true\n` or `false\n`
```

The current file (`doc.md`) SHOULD be a symbolic link to the latest version file. Each document's version files reside in their own subdirectory of `versions/`, at the same level as the document, named `v<N>` where N is the version number. The `archive-state` sidecar records current archive state separately from immutable version bytes. When absent, implementations MUST fall back to the latest version's legacy `archived` field; an explicit `false` sidecar overrides a legacy `archived: true` value.

### 9.4. Version File Format

Each version file MUST be prefixed with a store-managed frontmatter block. The block carries the store's own operational fields followed by any publisher-declared metadata.

**Version 1** (genesis):

```text
---
version: 1
archived: false
path: /docs/doc.md
---
<original document content>
```

**Version N (N > 1)**:

```text
---
version: <N>
archived: false
previous-hash: sha256-<64-char lowercase hex>
path: /docs/doc.md
---
<original document content>
```

`version`, `archived`, `previous-hash` (omitted for version 1), and `path` are operational fields owned by the store, written in that order. `version`, `archived`, and `previous-hash` are reserved: publishers MUST NOT set them, and a server MUST reject a PUBLISH whose metadata declares one. The `archived` field is retained in stored bytes for legacy-format fallback; newly written versions MUST set it to `false`. A server MUST derive current archive state from a legacy current version whose field is `true` when no separate operational archive state exists, but archive and unarchive operations MUST NOT rewrite the field.

`path` is the canonical path of the document the version was written to: a valid request path (§4.2) with a single leading slash, no empty, `.` or `..` segments, no trailing slash, and never the root `/`. The store writes it on every new version. Versions written before the field existed omit it, and readers MUST accept both forms. A version whose `path` names another document fails integrity checks (§9.6). The store's `path` is never returned as metadata. A publisher MAY still declare a `path` metadata key: it is ordinary publisher metadata, stored as `meta.path` and returned as `path`.

Publisher-declared metadata is written into the same block. The field names defined by the Open Knowledge Format (`type`, `title`, `description`, `resource`, `tags`, and `timestamp`) are written as **bare** frontmatter fields so the document's persisted metadata matches the OKF spec for the fields it covers; `tags` is serialized as a YAML flow list. Every other publisher key is written under a `meta.` prefix so it cannot collide with a reserved or OKF-recognized field. For example:

```text
---
version: 3
archived: false
previous-hash: sha256-<64-char lowercase hex>
path: /data/orders.md
meta.importance: 0.8
tags: [sales, revenue]
title: Orders
type: BigQuery Table
---
<original document content>
```

An implementation MAY bound the count and total size of publisher metadata fields (the reference implementation permits up to 50 keys totaling 4096 bytes; `user` and `classifier` (§8.1), which the server writes, are outside that total, and each identity or server-stamped value is at most 1024 bytes).

The store frontmatter is separate from any frontmatter that may exist in the original document content; the original content is stored verbatim after the closing delimiter. This block is stripped before a document body is served, so the relationship is one of representation, not interoperable transport: a demarkus document's *content model* is OKF-compatible, but a server does not by itself serve or ingest OKF bundles (see §13).

### 9.5. Hash Chain

Each version file (except version 1) MUST include a `previous-hash` field in its store frontmatter. The value is the SHA-256 hash of the complete raw bytes of the previous version file (including that file's own store frontmatter), formatted as `sha256-` followed by 64 lowercase hexadecimal characters.

This forms a hash chain:

```text
v1 (genesis)     v2                    v3
┌────────────┐   ┌─────────────────┐   ┌─────────────────┐
│ version: 1 │   │ version: 2      │   │ version: 3      │
│            │──►│ previous-hash:  │──►│ previous-hash:  │
│ content... │   │   sha256(v1)    │   │   sha256(v2)    │
└────────────┘   │ content...      │   │ content...      │
                 └─────────────────┘   └─────────────────┘
```

### 9.6. Chain Verification

To verify the integrity of a document's version history:

1. Read all retained version files, sorted by version number (oldest first).
2. For each version N after the oldest retained version:
   a. Compute `sha256(<raw bytes of version N-1 file>)`.
   b. Format as `sha256-<hex>`.
   c. Compare with the `previous-hash` value in version N's store frontmatter.
   d. If they do not match, the chain is broken at version N.
3. A retained version whose store frontmatter carries `path` (§9.4) different from the document's canonical path fails verification.

The oldest retained version is the verification root: its own `previous-hash` (absent for version 1, referencing a pruned file otherwise) is not checked.

If a version file that has a successor has been modified after publication, the hash recorded in the next version will not match, and the tampering is detected. The newest version has no successor, so the chain alone does not vouch for its bytes.

When retention pruning (§9.9) has removed the oldest versions, verification applies to the retained contiguous suffix. The oldest retained version's `previous-hash` references a deleted file and cannot be verified; every later link remains verifiable.

### 9.7. Immutability Enforcement

Servers MUST NOT overwrite existing version files. Before writing a new version file, the server MUST verify that no file exists at the target path. If the target file already exists, the write MUST fail.

### 9.8. Non-Document Files

A flat file present in the storage medium without version history never passed the protocol's write path: no token authorized it, no content contract validated it, and no hash chain anchors it. It is not a document (§11.9). Servers MUST NOT migrate such a file's content into version history; a PUBLISH to its path creates version 1 from the request body and replaces the file with the current-version pointer.

### 9.9. Version Retention

A publisher MAY bound a document's version history by declaring a `retention` metadata key on PUBLISH or APPEND. The value MUST be a positive integer; a server MUST reject a write whose `retention` value is not an integer or is less than 1.

When the newly written version N carries `retention: R` and more than R versions exist, the server MUST delete the stored version files with version numbers less than or equal to N − R, in ascending version order, after the write has succeeded. Deletion MUST stop at the first failure so the retained versions always form a contiguous suffix of the history (§9.6). The current version is never deleted; R ≥ 1 guarantees at least one version remains.

Retention is evaluated per write: a write that omits the key prunes nothing, regardless of what earlier versions declared. This holds for APPEND despite its metadata merge (§6.6): `retention` is never inherited from the base version, so an append prunes only when the append itself declares it. Absent retention, the default append-only model applies unchanged. Reads of a pruned version return not-found; VERSIONS lists only the retained versions.

A store MAY defer deleting a pruned version's bytes while replicas or readers that predate the write can still name them; reads of a pruned version return not-found from the write on. The reference GCS store deletes a pruned version's blob once no retained checkpoint names it and 24 hours have passed since the checkpoint that recorded the prune; a blob written before versions recorded their `path` (§9.4) is kept.

Retention is intended for generated documents that are republished wholesale (graph exports, indexes), where old versions carry no value. It is destructive: pruned versions are unrecoverable through the protocol. Clients SHOULD warn and require explicit confirmation before a write that sets `retention` on a document not known to be generated.

Pruning requires the `prune` operation (§11.8) besides the write authorization of the PUBLISH or APPEND that carries the key: unlike an archive, it cannot be undone. A server MUST answer a write that declares `retention` without `prune` with `not-permitted`, whether or not a version would be deleted, and MUST NOT store the write or drop the key. An empty-body PUBLISH that unarchives a document stores no version and prunes nothing, so it needs no `prune`. A write without `retention` never needs `prune`, whatever earlier versions declared. A server MUST record version deletions in its audit log, attributing them to the authenticated writer (in the reference implementation: path, pruned version range, and token label). A write whose commit outcome is unknown may still commit and prune, so the reference implementation then records the path, the retention count and the token label instead.

Because pruning is the store's only destructive operation, deletion targets MUST NOT be derived from request input: version numbers come from enumerating the document's own stored versions, and each deletion MUST be scoped to the document being pruned. A filesystem store MUST additionally confine every deletion to the store root with symlink escapes rejected at delete time (the reference implementation resolves every removal inside an `os.Root` anchored at the store root, so a planted or raced symlink cannot redirect a delete outside the store, and a version file that is itself a symlink is unlinked, never followed). A database store achieves the same confinement by binding deletions to the document's path and version-number parameters, never to interpolated request text.

## 10. Caching

### 10.1. ETag

The server MUST compute an ETag for every successful FETCH response. For a stored document, the ETag is the SHA-256 hash of the selected version's exact raw stored bytes (§9.4, before any frontmatter stripping), formatted as 64 lowercase hexadecimal characters. Because every storage backend persists identical stored version bytes, a document version's ETag is the same regardless of the backend serving it and remains stable through archive and unarchive operations. For an automatically generated directory index with no stored version, the ETag is the SHA-256 hash of the exact response body bytes.

### 10.2. Conditional Requests

Clients MAY include `if-none-match` and/or `if-modified-since` metadata in FETCH requests.

- `if-none-match`: If the value matches the selected version's ETag, the server MUST respond with `not-modified`.
- `if-modified-since`: If the selected version was not modified after the given RFC 3339 timestamp, the server MUST respond with `not-modified`.

When both are present, `if-none-match` takes precedence. If it matches, `not-modified` is returned without evaluating `if-modified-since`.

### 10.3. Not-Modified Response

A `not-modified` response MUST have an empty body and empty metadata (aside from the `status` field).

## 11. Security Considerations

### 11.1. Encryption

All Mark Protocol communication MUST be encrypted via TLS 1.3 or later. There is no plaintext mode. This ensures confidentiality and integrity of all document transfers.

### 11.2. Path Traversal

Servers MUST validate all request paths to prevent directory traversal attacks. The path validation algorithm MUST:

1. Normalise the path (resolve `.` and `..` segments).
2. Resolve symbolic links in the target path to detect symlink-based escapes.
3. Verify that the resolved absolute path is within the content root directory.

Servers MUST return `not-found` (not `not-permitted` or any other status) for path traversal attempts to avoid disclosing information about the filesystem structure outside the content root.

### 11.3. Size Limits

Servers MUST enforce the following limits:

| Resource | Limit |
|---|---|
| Request line | 4096 bytes |
| Request metadata | 65536 bytes (64 KB) |
| Document size (read and publish) | 1 MB (RECOMMENDED) |
| Directory listing entries | 1000 per page |
| Generated directory listing body | 1 MiB per page |
| WATCH block (fences included) | 8192 bytes |

### 11.4. No Tracking

The Mark Protocol is designed to minimise tracking. Conforming implementations:

- MUST NOT send user agent identification.
- MUST NOT send referrer information.
- MUST NOT use cookies or session identifiers.
- MUST NOT collect IP addresses beyond what QUIC requires for connection handling.
- SHOULD log only the operation, path, and status; no personally identifiable information.

### 11.5. No Client-Side Execution

The Mark Protocol serves markdown content only. There is no mechanism for executable content (scripts, active content, or client-side code execution). Clients MUST NOT execute any content received via the Mark Protocol.

### 11.6. Input Sanitisation

Servers MUST reject paths containing null bytes or control characters (codepoints below 32, except horizontal tab). Servers MUST sanitise all user-supplied strings before writing them to log files to prevent log injection attacks.

### 11.7. Symlink Safety

When the content directory or any document path involves symbolic links, the server MUST resolve all symlinks and verify that the final resolved path remains within the content root. Symlinks that escape the content root MUST be treated as `not-found`.

### 11.8. Authentication

The Mark Protocol uses capability-based token authentication. Tokens grant specific operations on specific path patterns; they do not identify users. A server that authenticates users does so on a separate bearer listener (below).

**Secure by default**: Servers MUST deny all publish operations when no token store is configured. Reads are public by default: read authentication is opt-in per path.

**Read authentication**: Tokens with the `read` operation protect specific paths. When any token grants `read` on a path pattern, requests to matching paths require a valid read token. Paths not covered by any read token remain public. This enables private intranets (protect `/**`) and mixed public/private servers (protect `/internal/**` while leaving the rest open).

Servers MUST enforce read auth on FETCH, LIST, VERSIONS, LOOKUP (§6.7) and WATCH (§6.8) operations. Versioned paths (e.g., `/doc.md/v2`) MUST check auth on the base path (`/doc.md`). The well-known manifest path (`/.well-known/agent-manifest.md`) is always public.

**Token storage**: The server stores SHA-256 hashes of tokens, never the raw tokens themselves. The token store is a TOML file:

```toml
[tokens]
"sha256-a1b2c3d4..." = { paths = ["/docs/**"], operations = ["publish"] }
"sha256-e5f6a7b8..." = { paths = ["/**"], operations = ["read", "publish"], expires = "2026-12-31T23:59:59Z" }
```

**Token fields**:

- `paths`: Array of glob patterns. `*` matches any single path segment (not recursive). `**` matches recursively: a trailing `/**` grants everything under the prefix, and an infix `/**/` matches any number of intermediate segments. At most one `**` per pattern.
- `operations`: Array of permitted operations (`read`, `publish`, `prune`, `govern`). `prune` lets a write the token may already make declare `retention` (§9.9); it implies no other operation, and none implies it. A broker MAY carry it on the writes of identities its operator names.

**Governance documents**: paths under `/.well-known/demarkus/` (publish policy, layout template, style guide, world descriptor) steer every other writer. A server MAY restrict them per world; on a restricting world, PUBLISH, APPEND and ARCHIVE of such a path MUST require the `govern` operation instead of `publish`, and the server MUST answer a writer without it `not-permitted`. The check MUST run on the path slash-cleaned and case-folded, so a spelling variant cannot reach the same document. `govern` does not imply `publish`, nor `publish` `govern`. A restricting server SHOULD issue `govern` only to operator credentials, never to an agent's token; a broker MAY carry it on the writes of identities its operator names as governors, each of which must still hold write access to the world.
- `expires`: OPTIONAL RFC 3339 timestamp. If present, the token is invalid after this time.

**Authentication flow**:

1. Client includes `auth: <raw-token>` in request metadata.
2. Server computes `sha256-<hex of SHA-256(raw-token)>`.
3. Server looks up the hash in its token store.
4. If not found: respond with `unauthorized`.
5. If found but the token does not grant the requested operation on the requested path: respond with `not-permitted`.
6. If authorised: proceed with the request.

**Token generation**: The `demarkus-token generate` tool creates cryptographically random tokens and appends their hashed entries to the token store file. The raw token is printed once and never stored by the server.

**Bearer listeners**: A server MAY run a separate listener on which the `auth` field carries an identity bearer (an OpenID Connect ID token, or a token its own authorization server signed) instead of a capability token. Each listener accepts one credential kind: a bearer listener MUST NOT honour a capability token, and a capability listener MUST NOT honour a bearer. On a bearer listener:

1. Every request MUST carry a bearer; a request without one, or with one that fails verification (signature, issuer, audience, expiry), is answered `unauthorized`.
2. The server authorises by identity: which worlds an identity may read, and on which paths it may publish, is the server's policy, not the token's. A verified identity the addressed server does not admit is answered `not-permitted`; a write outside the identity's scope is `not-permitted`.
3. The bearer MUST NOT be checked against the capability token store, so a path under read authorisation (above) stays closed on a bearer listener.
4. A WATCH (§6.8) ends with `unauthorized` and the last delivered cursor when the bearer expires; the client resumes with a fresh bearer.

A bearer identifies a user; unlike a capability token it is not a secret the server stores, and servers MUST NOT log it.

### 11.9. Versioned-Only Serving

Servers MUST only serve documents that have been written through the protocol, i.e., documents with at least one stored version (in the filesystem layout, a `versions/` directory containing at least one version file). Content present in the storage medium without version history (such as flat files placed directly on the filesystem) MUST be treated as `not-found` and MUST be excluded from LIST responses (§6.2). A directory whose subtree contains no documents MUST likewise be excluded.

This ensures every served document has:

- An immutable version chain
- SHA-256 hash chain for tamper detection
- Proper store frontmatter

## 12. Reserved Paths and Graph Snapshots

Paths matching `/sha256-<64 hex characters>` are reserved. A server MUST NOT create a document at such a path, MUST answer `not-found` to every read of one, and MUST refuse PUBLISH, APPEND, ARCHIVE and WATCH on one with `bad-request`. Content-addressed fetch, which these paths once served, was removed before 1.0 (ADR 0035); the reservation keeps the door open for an extension without colliding with documents. The `content-hash` response field (§6.1) remains, so a client can verify the body it received, and the `sha256-<64 hex>` form is still used by WATCH events (§6.8) and graph references below.

### 12.1 Atomic Graph Snapshots

Federation agents publish a strict graph snapshot at `/graph/manifest.md` alongside the single-document `/graph.md` export.

The `demarkus-graph-snapshot/v2` manifest records export time, completeness, total node and edge counts, active slot, and immutable descriptors for `nodes` and `edges` shards. Shards use `demarkus-graph-snapshot-shard/v2`, contain a fenced JSON payload, and live under `/graph/shards/{a|b}/<kind>-<part>.md`. Readers MUST accept v1 generations as having unknown source freshness; manifest and shard format versions MUST match. Older v1 readers reject v2 atomically. The `/graph.md` tables remain compatible.

Node payloads MAY carry an `observation` object: canonical logical document URL `source`, positive document `revision` when known, raw-version `etag`, outgoing-set `complete`, source `observed_at`, latest `attempted_at`, and bounded `problem` detail. Missing observations mean unknown freshness. Source revision comparisons MUST be scoped to the same source identity. Body hashes, manifest export timestamps and immutable shard versions MUST NOT substitute for source revisions. Metadata-only writes can change graph relations without changing the body hash. Archive state remains separate from source revision (§9.1).

Observations carry an extraction `view`: `document` for ordinary extraction or `federation` for the existing mark-only, loopback-filtered producer. Completeness is scoped to that view. Equal revision, etag and status across those views prefers `document` without treating filtered adjacency as a source conflict. Missing views have unknown extraction completeness and MUST NOT supersede complete observations.

An observation MAY also carry `highest_revision`, the highest previously observed revision of that same source. If present, it MUST be at least `revision`; surviving older topology MUST remain stale after the newer seed owner's withdrawal. It is not the containing shard's version.

The `/graph.md` export MAY append a `## Source observations` fenced JSON array of `{"url": "...", "observation": {...}}` rows. Existing node and edge tables are unchanged. Strict readers MUST reject malformed, duplicate or unmatched observation rows before applying the export. Readers without sidecar support retain topology with unknown freshness. Revision selection, last-good preservation and bounded revalidation policy are documented in [ADR 0013](https://github.com/latebit-io/demarkus/blob/c0ade5b7/docs/adr/0013-graph-source-freshness.md).

Publishers stage and verify the inactive slot before compare-and-swapping the manifest. Readers fetch every shard through its version path and verify version, byte count, content hash, kind, part, and aggregate counts before applying any rows. A failed fetch or integrity check leaves the previous local graph state and seed etag unchanged.

Snapshot-aware readers prefer `/graph/manifest.md` and fall back to `/graph.md` only when the manifest is `not-found`. Federation agents publish the snapshot first and `/graph.md` second. Generated graph documents are `/graph.md`, `/graph/manifest.md` and every document under `/graph/shards/` or `/graph/worlds/`. They are data about the graph, not part of it: a graph builder MUST NOT read them for links and MUST NOT record them as nodes or as link targets, and LOOKUP omits them (§6.7).

Manifest retention does not permit shard retention while a retained manifest can reference an older shard version: shards remain unpruned until a reference-aware collector can prove no retained manifest version names them. A fixed shard window is unsafe because failed or concurrent staging can advance shard versions without advancing manifest history.

## 13. Future Extensions

The following features are planned but not part of this specification:

- **Federation**: Cross-server content mirroring and discovery.
- **OKF interop**: An import/export codec that reads and emits [Open Knowledge Format](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md) bundles. demarkus already aligns its persisted document metadata with OKF field names (§9.4), so a single document's content model is OKF-compatible; the planned codec adds bundle-level round-tripping (frontmatter on the served document, `index.md`/`log.md` conventions, bundle-relative links), validated against the OKF reference sample bundles. demarkus remains a superset at the system level; it layers versioning, a hash chain, QUIC transport, capability auth, and LOOKUP discovery on top of an OKF-compatible document.

These will be specified in future versions of this document.

## 14. Protocol Constants

| Constant | Value |
|---|---|
| Default port | 6309 (UDP) |
| ALPN identifier | `mark` |
| URI scheme | `mark` |
| TLS minimum version | 1.3 |
| Max request line | 4096 bytes |
| Max request metadata | 65536 bytes |
| Recommended max document size | 1 MB |
| Recommended max directory entries | 1000 |
| Default LOOKUP limit | 10 |
| Recommended max LOOKUP results | 1000 |
| Max LOOKUP snippet | 240 bytes |
| Max WATCH block | 8192 bytes |
| WATCH heartbeat interval | 20 s (RECOMMENDED) |
| WATCH MCP binding `_meta` prefix | `demarkus.io/` |
| Hash algorithm | SHA-256 |
| Hash format | `sha256-<64 lowercase hex chars>` |
| Default OKF type | `Document` |

## 15. References

- RFC 2119: Key words for use in RFCs to Indicate Requirement Levels
- RFC 9000: QUIC: A UDP-Based Multiplexed and Secure Transport
- RFC 8446: The Transport Layer Security (TLS) Protocol Version 1.3
- RFC 3986: Uniform Resource Identifier (URI): Generic Syntax
- RFC 6066: Transport Layer Security (TLS) Extensions
- RFC 3339: Date and Time on the Internet: Timestamps
- CommonMark Specification: <https://spec.commonmark.org/>
- YAML 1.2 Specification: <https://yaml.org/spec/1.2/>

---

> Mark Protocol Specification: "The web we want, not the web we got."

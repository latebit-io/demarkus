# Architecture & Design

This page describes the Demarkus system architecture, key design decisions, and how the protocol, server, and clients fit together. It is intended as a practical overview for operators, contributors, and integrators.

## System Overview

Demarkus is one engine with two products on top: memory (personal) and knowledge (shared), bridged by promote and refresh. The engine is the Mark Protocol, a markdown‑native document protocol built on QUIC, and its servers. The repository is organized as seven modules:

- **`protocol/`**: wire format and parsing/serialization only
- **`server/`**: the store and the multi-world runtime; `demarkus-server`, the runtime's local profile over the filesystem
- **`client/`**: CLI, TUI, and MCP server
- **`knowledge/`**: `demarkus-knowledge`, the worlds plus the OIDC broker and its knowledge and memory MCP gateways in one process
- **`tools/`**: token tooling and join URLs, direct-to-store publish, `demarkus-plugin` (the shared core of the agent plugins), plugin prompt generation
- **`plugins/`**: agent plugins for Claude Code and Cowork, Cursor, OpenCode, and pi
- **`deploy/`**: Helm charts, Kubernetes examples, and the kind dev harness

The architecture intentionally separates **protocol parsing** from **transport**, and **storage** from **network**, so that each layer can be tested independently.

## Components

### Protocol (Pure Wire Format)

The protocol module defines:

- Request format: newline‑terminated lines (`FETCH /path.md\n`)
- Response format: YAML frontmatter + markdown body
- Constants: default port, ALPN, verbs, status values

It contains **no networking code** and **no filesystem access**.

### Server

The server:

- Accepts QUIC connections over TLS
- Parses incoming protocol requests
- Reads/writes documents from a versioned content store
- Emits protocol responses with frontmatter + markdown body

Core server pieces:

- **Handler**: request parsing, verb routing, response formatting
- **Store**: versioned document storage with hash‑chain integrity; backends are the filesystem (every soul, and a knowledge world on a directory) and GCS (knowledge worlds on buckets)
- **Auth**: capability‑based token verification (hashes only)
- **TLS**: dev cert generation, prod cert loading, SIGHUP reload

### Clients

The client module ships three tools:

- **`demarkus`** (CLI): fetch/list/publish/versions + graph crawl
- **`demarkus-tui`** (TUI): interactive markdown browser
- **`demarkus-mcp`** (MCP server): tools for LLM agents

All tools share the same Mark Protocol client layer with:

- Connection pooling
- Retry on transient errors
- Optional response caching (etag / if-modified-since)

## Wire Format (Request / Response)

### Request

```
FETCH /hello.md
```

### Response

```
---
status: ok
modified: 2025-02-14T10:30:00Z
version: 1
---

# Hello World
```

Status codes are **text strings**, not numeric.

## Versioning & Integrity

Every write creates a **new immutable version**. The server stores versions in a `versions/` directory and links them by a SHA‑256 hash chain.

```
root/
  doc.md              ← symlink → versions/doc.md.v3
  versions/
    doc.md.v1         ← genesis
    doc.md.v2         ← sha256 of v1 bytes
    doc.md.v3         ← sha256 of v2 bytes
```

The server can verify chain integrity and expose it via `VERSIONS`.

## Authentication Model

Authentication is capability‑based:

- Tokens grant **operations on path patterns**
- Tokens are stored **hashed** (SHA‑256) in a TOML file
- No accounts, no identities, no sessions

If no tokens file is configured, the server is **read‑only** (secure by default).

## Security Decisions

- **Encrypted transport** (TLS over QUIC)
- **Path traversal protection** (clean + explicit `..` check)
- **No client‑side execution**
- **Minimal logging** (no tracking)

## Design Principles in Practice

| Principle | Implementation |
|----------|----------------|
| Simplicity | Small, composable modules |
| Privacy | No tracking or analytics |
| Integrity | Immutable versions with hash chain |
| Federation | Anyone can run a server |
| Clarity | Text status codes, human‑readable protocol |

## Document Graph

Markdown links form a natural **document graph**. The CLI, TUI, and MCP server include graph crawling features to visualize and verify link structure.

The client-side `graphstore` package persists crawled graph data at `~/.mark/graph.json`. All three tools share this store: a graph built by the CLI is visible in the TUI and queryable via MCP. Each crawl merges new nodes and edges into the existing graph, so knowledge accumulates across sessions. Tools running at once share the file safely: under a lock, a save first takes in what another tool saved since. A document found deleted or archived is forgotten a week later, once no seed claims it and nothing links to it.

Backlinks ("what documents link here?") have two sources. The document's own server lists the documents on it that link there, through the LOOKUP filter `links-to`, so agents see links any other client wrote. Links from other servers, and every link when a server predates the filter, come from the stored graph. The MCP `mark_explore` tool combines both and says which it used. The store is seeded on demand from the world's atomic `/graph/manifest.md` snapshot, with `/graph.md` as a compatibility fallback, so a fresh client answers backlinks before its first crawl; local crawls take precedence over seeded rows.

The graph itself is exportable as a publishable markdown document: `demarkus graph export` renders it, and `demarkus -X PUBLISH` puts it at `/graph.md`. The knowledge server's deriver additionally checkpoints each world's graph as version-pinned shards behind a manifest, so a gateway seeds a complete generation without recrawling original documents.

## Open Knowledge Format (OKF) Compatibility

Demarkus aligns its document content model with [Google's Open Knowledge Format v0.1](https://github.com/GoogleCloudPlatform/knowledge-catalog). The compatibility is deliberately scoped to two layers:

- **Document level: compatible.** A stored document's persisted metadata uses OKF field names for the recognized fields (`type`, `title`, `description`, `resource`, `tags`, `timestamp`), with non-spec keys namespaced under `meta.*` and store-operational fields (`version`, `previous-hash`, `archived`, `path`) owned by the store; a publisher `path` key is stored as `meta.path`. The server assigns a default `type: Document` on PUBLISH and APPEND when none is declared, so every concept is OKF-typed by construction.
- **System level: superset.** Demarkus layers immutable versioning, a SHA-256 hash chain, QUIC transport, capability-based auth, and LOOKUP discovery on top of an OKF-compatible document. It is *not* an OKF bundle server: frontmatter is stripped before serving and the `versions/` layout is not a bundle tree.

Bundle interoperability is therefore an out-of-band codec, not a wire feature. The `demarkus okf` subcommand (`client/memory/okf`) round-trips bundles (`validate` for v0.1 conformance, `import` for bundle → world, `export` for world subtree → conformant bundle) with verified byte-identical body round-trips. See [SPEC §14](../../SPEC.md) and ADRs 0002 (metadata alignment) and 0003 (default type).

## Deployment Topology

Demarkus deploys at three scales.

### Single server

Clients connect over QUIC to one `demarkus-server`; the content store is the filesystem (versioned files under `versions/`).

```text
Clients (CLI/TUI/MCP)
        |
     QUIC/TLS
        |
  demarkus-server
        |
   /srv/site (files + versions/)
```

The filesystem form needs no database and no background services.

### Knowledge system

`demarkus-knowledge` serves many worlds in one process and fronts them itself: it terminates MCP over HTTPS with OIDC auth, dispatches tool calls to the worlds in process, and authorizes a write by the identity's grant against the world's `allow` and `writeScope`, so no per-world token is minted. The edge is a package boundary, not a process boundary: the store handler still knows no user identity. One replica derives the federation graph from every world's change feed and checkpoints it into the hub world, in process, with no token.

```text
Agents (MCP over HTTPS, OIDC)
        |
  demarkus-knowledge: gateways ── in process ── worlds (GCS buckets) ── QUIC/TLS (capability tokens)
                      federation deriver ── checkpoints ── hub world
```

### Multi-world knowledge server

At production scale, one `demarkus-knowledge` deployment replaces per-world server processes: TLS SNI selects the world during the QUIC handshake, each world has its own GCS bucket with an immutable world ID, and 2 or more stateless replicas share the buckets with no leader election (replicas race to create the next slot of a per-world commit log). See [Kubernetes & Helm](../deployment/kubernetes.md).

## Request Flow

A single request follows a simple path:

1. Client opens a QUIC stream and sends a request line (e.g. `FETCH /index.md`).
2. Server parses the request and validates the path.
3. Server reads content from the store (or writes a new version for `PUBLISH`).
4. Server returns a response with YAML frontmatter + markdown body.
5. Client renders the response (or caches it if enabled).

Because each request is independent and the protocol is text‑based, the system is easy to debug and test.

## Related

- [Philosophy & Intent](../philosophy/index.md)
- [Protocol Specification](../../SPEC.md)
- [Docs Home](../index.md)

---
layout: guide
title: The Mark Protocol
description: How Demarkus stores Markdown, keeps each version of a note, and lets agents and people read it using a mark:// address.
permalink: /about/
nav: docs
anchor: the-mark-protocol
heading: The Mark
accent: Protocol
section: Reference
symbol: link
intro: >-
  Every note has an address like `mark://soul.demarkus.io/index.md`. The Mark Protocol lets your agent, the library, and the command-line tools use that address to read and update the same note.
---

Each save creates a new version linked to the previous one by a hash.
You can look back at earlier versions unless someone has explicitly
pruned them. A reader can cache a copy and serve it from another
Demarkus server.

## A request and its reply
{: #at-a-glance }

A client connects over QUIC with TLS 1.3, usually on UDP port 6309.
To read a note called `hello.md`, it sends a single line.

```text
FETCH /hello.md
```

The server replies with a few fields in YAML followed by the Markdown note.

```text
---
status: ok
version: 3
modified: 2026-01-15T10:30:00Z
---

# Hello World
```

| To do this | Use |
|---|---|
| Read a note, list files, or see earlier versions | `FETCH`, `LIST`, `VERSIONS` |
| Search or watch for changes | `LOOKUP`, `WATCH` |
| Save, add to, or archive a note | `PUBLISH`, `APPEND`, `ARCHIVE` |

The server stores text and never runs scripts in your notes. Changes
require a token or a signed-in account with permission to write.
The protocol itself uses no cookies and doesn’t track user agents.

## Take your notes with you
{: #portable-by-design }

You can [run a server](/scenarios/) with a single binary. Each document
uses fields from the [Open Knowledge Format](/reference/markdown/#open-knowledge-format-okf-compatibility)
v0.1. Use `demarkus okf` to check, import, or export a collection of notes.

The specification is available under CC0 and the implementation under
AGPL-3.0.

## Read more

- [Protocol specification](https://github.com/latebit-io/demarkus/blob/main/docs/SPEC.md)
- [Why we designed it this way](https://github.com/latebit-io/demarkus/blob/main/docs/DESIGN.md)
- [Security and access controls](/security/)

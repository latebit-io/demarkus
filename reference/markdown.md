---
layout: guide
title: Writing in Markdown
description: Write knowledge documents in Markdown, add metadata, link related decisions, and move documents between tools with the Open Knowledge Format.
permalink: /reference/markdown/
anchor: supported-markdown-features
heading: Writing in
accent: Markdown
section: Reference
symbol: pen
intro: >-
  Save each knowledge document as a UTF-8 Markdown file with a `.md` extension. Headings let your agent read one section at a time. Links point it to related documents.
---

## How Markdown appears in each tool
{: #the-short-version }

Demarkus keeps the Markdown you send. How it looks depends on where
you read it.

- The command-line client returns Markdown.
- An agent can request a full document, an outline, or a single section.
- The [library](/library/) can display Mermaid diagrams and KaTeX math.
- The [terminal browser](/reference/tui-keybindings/) uses [Glamour](https://github.com/charmbracelet/glamour) and [goldmark](https://github.com/yuin/goldmark) to display CommonMark, GitHub Flavored Markdown, and definition lists.

The examples below cover the terminal browser.

## CommonMark

Use [CommonMark](https://commonmark.org/) for the parts of a document you
want everyone to be able to read.

| Format | Markdown |
|---|---|
| Headings | `# Title`, `## Section`, or a line of `===` or `---` under a heading |
| Emphasis | `*italic*`, `**bold**`, `***both***` |
| Inline code | `` `code` `` |
| Block quote | `> Quoted text` |
| Lists | `- Item` or `1. Item`. Indent to nest another list. |
| Links | `[Read the decision](decision.md)` or `[text](url "title")` |
| Reference links | `[text][label]` with `[label]: url` elsewhere in the document |
| Images | `![Description](url)` |
| Automatic links | `<https://example.com>` or `<user@example.com>` |
| Horizontal rule | `---`, `***`, or `___` |

You can use paragraphs, soft and hard line breaks, and indented or
fenced code blocks. Add a language after the opening fence for syntax
highlighting.

## GitHub Flavored Markdown (GFM)

Separate table columns with vertical bars. Put a row of dashes between
the headings and the first row of data.

```md
| Decision | Status |
|----------|--------|
| Release on Tuesdays | Agreed |
```

Write `~~old text~~` for strikethrough and `- [ ]` or `- [x]` for task
lists. The terminal browser also makes plain URLs clickable. To make
sure a link appears on the [graph](/graph/), use a Markdown link.

## Definition lists

Put a term on its own line. Start each definition with a colon and a space.

```md
Release day
: The day we publish updates.
: We use Tuesdays because the whole team is available.
```

## Metadata

A title and tags help your agent find a document later. When you publish,
send these and other metadata fields separately from the Markdown body.

### What the server stores
{: #server-managed-frontmatter }

Each saved version starts with a YAML block called frontmatter.
An architecture document might look like this on disk.

```yaml
---
version: 3
archived: false
previous-hash: sha256-abc123…
path: /architecture.md
type: Document
title: Payment Service Architecture
tags: [architecture, payments]
meta.author: Fritz
---
<your body here>
```

- The server manages `version`, `previous-hash`, and `archived`. It rejects requests that try to set them. Archiving leaves existing versions intact.
- Standard Open Knowledge Format fields keep their names. The server saves `tags` as a YAML list.
- Other fields you supply get a `meta.` prefix, as in `meta.author`.

The server removes this block from the body before it sends the document to
a reader. You can still read your fields in the response metadata.

### Add your own fields
{: #publisher-metadata }

Pass `type`, `title`, `description`, `resource`, `tags`, and `timestamp`
as request metadata on `PUBLISH`. You can also supply custom fields.

If you leave out `type`, the server uses `Document` for `PUBLISH` and
`APPEND`. The reserved files `index.md` and `log.md` are exceptions.

### Fields calculated when you read
{: #response-fields-computed-not-stored }

On `FETCH`, the server uses the saved version to calculate `modified`,
`etag`, and `content-hash`. These fields appear in the reply.

### What happens if a document starts with `---`?
{: #if-you-write-----at-the-top-of-your-body }

YAML at the top of your Markdown stays in the document body. Some teams’
publishing rules reject it. Use the request metadata for fields you
want Demarkus to recognize.

## Open Knowledge Format (OKF) compatibility

Knowledge documents use the standard fields from
[Google’s Open Knowledge Format v0.1](https://github.com/GoogleCloudPlatform/knowledge-catalog).
Demarkus also keeps version history and a chain of SHA-256 hashes for
each document.

To move documents between tools, use the `demarkus okf`
commands. A bundle is a directory of Markdown files with their metadata.
The Mark Protocol sends individual documents over the network, so copying
the server’s `versions/` folder won’t produce a bundle.

| Task | Command |
|---|---|
| Check a bundle against OKF v0.1 | `demarkus okf validate <bundle-dir>` |
| Import a bundle into a space | `demarkus okf import <bundle-dir> mark://host/prefix` |
| Export a folder and its documents | `demarkus okf export mark://host/prefix <out-dir>` |

During import, Demarkus adapts links that start at the bundle root and
warns when it has to adjust metadata. See section 9.4 of the
[protocol specification](https://github.com/latebit-io/demarkus/blob/main/docs/SPEC.md)
for the field mapping.

## Terminal display limits
{: #what-is-not-supported }

The terminal browser doesn’t render footnotes, math, Mermaid, PlantUML,
embedded SVG, wiki links, transclusions, or custom containers. Most raw
HTML appears without styling. Use Unicode emoji directly in place of
shortcodes like `:smile:`.

## Which links appear in the graph?
{: #link-graph }

Use `[decision](decision.md)` or a reference link like `[decision][id]`
with `[id]: decision.md` elsewhere in the file.

The graph follows those two kinds of Markdown links. It skips plain
URLs, angle-bracket links, and `[[wiki links]]`, even if your browser
makes them clickable.

To say how two documents relate, add a field such as `rel-depends-on`.
The [graph](/graph/#typed-relations) records named relationships
separately from ordinary links and tracks the source version.

## Document size

| Part of the document | Limit |
|---|---|
| Markdown body | 1 MiB (1,048,576 bytes) |
| Metadata you supply | 50 fields and 4,096 bytes in total, including the saved tags list |
| Request metadata | 64 KiB, including protocol fields |

## Why use a small set of formats?
{: #why-so-minimal }

The same document should make sense in an editor, a terminal, a browser,
and an agent’s response. Standard Markdown keeps the text readable in
all four. Readers that support diagrams and math can add those features
without changing the original Markdown.

If something you need is missing, [open an issue](https://github.com/latebit-io/demarkus/issues)
with an example.

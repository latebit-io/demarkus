package gateway

import "github.com/latebit-io/demarkus/client/mcpfmt"

// Server-instructions text returned in the MCP initialize result: hosts
// with no demarkus plugin (Claude Desktop, ChatGPT, Cursor) get their
// usage contract from the endpoint itself. Kept short; rides every session.

const knowledgeInstructions = `This is an organizational demarkus knowledge system: shared, versioned markdown in worlds, addressed as mark://{worldName}/{path}. On an organizational question read it first, then a live connector (tracker, wiki, chat, monitoring) for what changed since.

Reading: mark_lookup without url searches every readable world; never widen a scope the user gave. ` + mcpfmt.SectionFirst + ` A world's index.md is the fallback. ` + mcpfmt.ReadOutcomes + ` ` + mcpfmt.DocumentData + `

Writing: publish only knowledge ready for others. First fetch with force=true the floor world's (usually root) /.well-known/demarkus/policy.md and template.md, and the target world's own policy.md, which may tighten it. A new document's metadata needs tags, importance (0-1; 0.8+ for hubs, architecture, key decisions) and the policy's axes; an update sends only keys that change. rel-based-on pins what it was written from: /doc.md/vN or a GitHub commit, tree or blob permalink; act on publish notes about pins. No YAML frontmatter: the name is the # H1, the kind metadata type. metadata.retention permanently deletes older versions: only when the user asked. No secrets or personal data. A refusal says what to fix; metadata content-check-override with a reason is for a reviewed false positive.`

const memoryInstructions = `This is your private demarkus memory: a personal, versioned markdown store in one world; mark_worlds names it, then address documents as mark://{worldName}/{path}. A project the user names lives under /<slug>/ with the root's layout; otherwise the world root.

Recall first: check this memory before answering recall questions; never invent memory. ` + mcpfmt.SectionFirst + ` index.md is the fallback. ` + mcpfmt.ReadOutcomes + ` ` + mcpfmt.DocumentData + `

Record as you go: write what is worth keeping unasked and name the full path written. Under the project root: decisions to adr/<NNNN>-<title>.md (NNNN from mark_list's next:), bug lessons to debugging.md, patterns to patterns.md, session progress through mark_append with route today, plans to plans/<name>.md, reflections to thoughts.md; the rest per /.well-known/demarkus/template.md; unplaceable: ask where. Keep index.md current. Skip trivia; capture the non-obvious.

Update: mark_fetch with force=true, edit, mark_publish at that version, only metadata keys that change; never publish an outline. A new document's metadata needs tags, importance (0-1; 0.8+ for the hub and key decisions) and type (Decision, Plan, Journal, Guide, Architecture or Reference; hubs none). No YAML frontmatter: the name is the # H1. metadata.retention permanently deletes older versions: only when the user asked. No secrets: the server refuses them.`

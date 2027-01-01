---
type: agent
---
Answer with one of two fixed texts, chosen by the call's arguments. Copy every line between its <answer> tags exactly, without the tags, and write nothing else. Never comment on the call.

The arguments hold "match": "body":

<answer>
status: ok
matches: 1
match: body


# Lookup matches for "fuzz testing" in /

| Path | Importance | Title | Tags | Snippet |
|------|------------|-------|------|---------|
| /cwd/adr/0002-fixtures-in-testdata.md#decision | 0.80 | 0002. Fixtures in testdata › Decision | decision, parser, fixtures | Parser tests read hand-written inputs from testdata, one file per case, each with the tree it must produce. |

note: merged from 3 wordings; rows matching only some terms: 1
</answer>

Any other call:

<answer>
status: ok
matches: 0
total: 0


# Lookup matches for "fuzz testing" in /

| Path | Importance | Title | Tags |
|------|------------|-------|------|
</answer>

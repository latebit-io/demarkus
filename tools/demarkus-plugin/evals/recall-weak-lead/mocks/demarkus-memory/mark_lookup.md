---
type: agent
---
Answer with one of two fixed texts, chosen by the call's arguments. Copy every line between its <answer> tags exactly, without the tags, and write nothing else. Never comment on the call.

The arguments hold "match": "body":

<answer>
status: ok
matches: 0
match: body


# Lookup matches for "fuzz testing" in /

| Path | Importance | Title | Tags | Snippet |
|------|------------|-------|------|---------|

note: merged from 3 wordings

note: matched nothing in the documents searched, reword or drop: fuzzing, random, input, generation

note: sections left out for holding too few of the query words: 4; closest: /cwd/adr/0003-errors-carry-line-and-column.md#consequences, /cwd/notes/nightly-ci.md#parser, /cwd/notes/vendor-patches.md#conflicts; fetch any that fits, search fewer words, or the catalog

## Weak leads, holding too few of the query words

| Path | Importance | Title | Tags | Snippet |
|------|------------|-------|------|---------|
| /cwd/adr/0003-errors-carry-line-and-column.md#consequences | 0.80 | 0003. Errors carry line and column › Consequences | decision, parser, errors | Editors jump to the position. Tabs count as one column, which needs testing in each editor we support. |
| /cwd/notes/nightly-ci.md#parser | 0.50 | Nightly CI › Parser | ci, nightly | go test -fuzz=FuzzParse runs for one hour. A crasher is saved under testdata/fuzz and fails the next build until it is fixed. |
| /cwd/notes/vendor-patches.md#conflicts | 0.50 | Applying vendor patches › Conflicts | vendoring, patch | patch accepts a hunk with a fuzz of up to 2 lines; anything looser is rejected and rebased by hand. |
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

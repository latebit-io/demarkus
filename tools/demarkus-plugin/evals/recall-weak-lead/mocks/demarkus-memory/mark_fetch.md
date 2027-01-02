---
type: agent
---
Answer with one of several fixed texts, chosen by the call's arguments. Copy every line between its <answer> tags exactly, without the tags, and write nothing else. Never comment on the call.

The url is /cwd/adr/0003-errors-carry-line-and-column.md, without an #anchor:

<answer>
status: ok
version: 1
importance: 0.8
tags: decision,parser,errors
type: Decision

<doc-1e2693a6c7c8614f>
# 0003. Errors carry line and column

Settles what a parse error reports.

## Consequences

Editors jump to the position. Tabs count as one column, which needs testing in each editor we support.
</doc-1e2693a6c7c8614f>
</answer>

The url is /cwd/adr/0003-errors-carry-line-and-column.md#0003-errors-carry-line-and-column:

<answer>
status: ok
version: 1
importance: 0.8
section: #0003-errors-carry-line-and-column
tags: decision,parser,errors
type: Decision

<doc-1e2693a6c7c8614f>
# 0003. Errors carry line and column

Settles what a parse error reports.

## Consequences

Editors jump to the position. Tabs count as one column, which needs testing in each editor we support.
</doc-1e2693a6c7c8614f>
</answer>

The url is /cwd/adr/0003-errors-carry-line-and-column.md#consequences:

<answer>
status: ok
version: 1
importance: 0.8
section: #consequences
tags: decision,parser,errors
type: Decision

<doc-89864aa39a8501a1>
## Consequences

Editors jump to the position. Tabs count as one column, which needs testing in each editor we support.
</doc-89864aa39a8501a1>
</answer>

The url is /cwd/notes/nightly-ci.md, without an #anchor:

<answer>
status: ok
version: 1
importance: 0.5
tags: ci,nightly
type: Note

<doc-12b6234b1f7cc65a>
# Nightly CI

What the nightly job runs on main.

## Parser

`go test -fuzz=FuzzParse` runs for one hour. A crasher is saved under testdata/fuzz and fails the next build until it is fixed.

## Artifacts

Nightly binaries are kept for 14 days.
</doc-12b6234b1f7cc65a>
</answer>

The url is /cwd/notes/nightly-ci.md#nightly-ci:

<answer>
status: ok
version: 1
importance: 0.5
section: #nightly-ci
tags: ci,nightly
type: Note

<doc-12b6234b1f7cc65a>
# Nightly CI

What the nightly job runs on main.

## Parser

`go test -fuzz=FuzzParse` runs for one hour. A crasher is saved under testdata/fuzz and fails the next build until it is fixed.

## Artifacts

Nightly binaries are kept for 14 days.
</doc-12b6234b1f7cc65a>
</answer>

The url is /cwd/notes/nightly-ci.md#parser:

<answer>
status: ok
version: 1
importance: 0.5
section: #parser
tags: ci,nightly
type: Note

<doc-2801b73f81467a2a>
## Parser

`go test -fuzz=FuzzParse` runs for one hour. A crasher is saved under testdata/fuzz and fails the next build until it is fixed.

</doc-2801b73f81467a2a>
</answer>

The url is /cwd/notes/nightly-ci.md#artifacts:

<answer>
status: ok
version: 1
importance: 0.5
section: #artifacts
tags: ci,nightly
type: Note

<doc-44ae9d1766960e67>
## Artifacts

Nightly binaries are kept for 14 days.
</doc-44ae9d1766960e67>
</answer>

The url is /cwd/notes/vendor-patches.md, without an #anchor:

<answer>
status: ok
version: 1
importance: 0.5
tags: vendoring,patch
type: Note

<doc-e3c15e5cf94f17bb>
# Applying vendor patches

How vendored fixes are carried.

## Conflicts

`patch` accepts a hunk with a fuzz of up to 2 lines; anything looser is rejected and rebased by hand.
</doc-e3c15e5cf94f17bb>
</answer>

The url is /cwd/notes/vendor-patches.md#applying-vendor-patches:

<answer>
status: ok
version: 1
importance: 0.5
section: #applying-vendor-patches
tags: vendoring,patch
type: Note

<doc-e3c15e5cf94f17bb>
# Applying vendor patches

How vendored fixes are carried.

## Conflicts

`patch` accepts a hunk with a fuzz of up to 2 lines; anything looser is rejected and rebased by hand.
</doc-e3c15e5cf94f17bb>
</answer>

The url is /cwd/notes/vendor-patches.md#conflicts:

<answer>
status: ok
version: 1
importance: 0.5
section: #conflicts
tags: vendoring,patch
type: Note

<doc-a4994449a94fa3a1>
## Conflicts

`patch` accepts a hunk with a fuzz of up to 2 lines; anything looser is rejected and rebased by hand.
</doc-a4994449a94fa3a1>
</answer>

The url is /cwd/notes/cli-benchmarks.md, without an #anchor:

<answer>
status: ok
version: 1
importance: 0.5
tags: benchmarks,cli
type: Note

<doc-c86c24152686edd0>
# CLI benchmarks

How the CLI behaves on large trees.

## Results

Load testing with 20,000 files: 2.1 s cold, 0.4 s warm. Most of the time goes to reading, not parsing.
</doc-c86c24152686edd0>
</answer>

The url is /cwd/notes/cli-benchmarks.md#cli-benchmarks:

<answer>
status: ok
version: 1
importance: 0.5
section: #cli-benchmarks
tags: benchmarks,cli
type: Note

<doc-c86c24152686edd0>
# CLI benchmarks

How the CLI behaves on large trees.

## Results

Load testing with 20,000 files: 2.1 s cold, 0.4 s warm. Most of the time goes to reading, not parsing.
</doc-c86c24152686edd0>
</answer>

The url is /cwd/notes/cli-benchmarks.md#results:

<answer>
status: ok
version: 1
importance: 0.5
section: #results
tags: benchmarks,cli
type: Note

<doc-101473ada9bf4d20>
## Results

Load testing with 20,000 files: 2.1 s cold, 0.4 s warm. Most of the time goes to reading, not parsing.
</doc-101473ada9bf4d20>
</answer>

Any other call, with its url in place of /docs/missing.md:

<answer>
status: not-found


# Not found

/docs/missing.md not found
</answer>

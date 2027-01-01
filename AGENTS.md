# AGENTS.md

Instructions for any coding agent working in this repository.

## Six rules of agent-assisted development

Every new feature, feature revision and refactor follows them, and code it
touches follows them strictly.

1. **Start with code and project guidelines.** Before building, create the
   initial code and project guidelines, drafted from a short questionnaire the
   developer answers. For demarkus they are this file.
2. **Repeated corrections become deterministic checks.** When the developer
   keeps correcting the same thing, turn it into a lint, test, hook or
   pre-commit script, not another prompt line. `scripts/check-comment-length.sh`
   is one.
3. **Done means proven.** Prove the change works with test output, a run
   transcript or a screenshot. A claim without evidence is not done.
4. **Use it like a person would.** Run the binary, drive the TUI, call the
   server or the MCP tools, follow the README. Passing unit tests alone is not
   use.
5. **The builder does not review.** Review comes from a separate agent or a
   fresh context, given the code, not the builder's conclusions.
6. **One-way operations need confirmation.** Before an irreversible or outward
   operation (sending email, publishing, deleting, deploying), get the
   developer's confirmation that it works and may proceed.

## How I work

- No sycophancy — on code or ideas. Critically review before presenting: layering
  violations, missing edge cases, state desync, stale references, channel blocking,
  rune vs byte vs cell-width confusion, silent error paths, leaky abstractions,
  wrong architectural layer, unbounded long-lived state, substrings or subslices
  that pin a larger buffer.
- Memory tracks live data, not history. Long-lived state (globals, caches,
  indexes, snapshots) dies with its owner or evicts; a cap is not eviction.
  Clone what you keep from a larger buffer. New long-lived state ships with a
  `memtest.Retained` test on production-shaped data.
- Challenge ideas before agreeing: what's the downside? what breaks? what's the
  simpler alternative? is this the right problem? Push back when something doesn't
  hold up — disagreement backed by reasoning is expected.
- Never silently swallow errors. Every error is explicitly handled — logged or
  surfaced. No `_ = fn()` without a comment saying what is dropped.
- **No comments unless mandatory.** Only add comments required by the
  compiler, tooling or an explicit repository rule. Use names, types and
  tests to express intent and enforce invariants. Put rationale in the PR
  or an ADR. Omit optional documentation, script headers and narration.
  - Keep required prose to one line and at most 10 words. This includes
    linter-required documentation, what `_ = fn()` drops and the required
    reason for a `//nolint` suppression.
  - Preserve required directives, shebangs, Go example output and generated
    files. The length limit applies to any prose added to a directive.
  - Remove optional comments in code you change. Leave untouched code alone.
  - Move files with `git mv`, or the check treats every line as new.
  - `scripts/check-comment-length.sh` (pre-commit and CI) fails on a touched
    comment over one line or 10 words in Go, TypeScript, JavaScript, scripts,
    configs and Helm templates. It reads the working tree, not the index:
    restage before committing. CI checks the pull request merged into main.
  - `tools/commentcheck` (pre-commit and CI) fails on a touched Go comment
    that is not a linter-required doc comment, a directive, a deprecation,
    example output, a cgo preamble or a note on an ignored error.
- After each implementation, run tests and `bash pre-commit.sh`.
- Builds go to `<module>/bin/`: `make`, or `go build -o bin/<name>`. Never a bare
  `go build` of a main package or `go test -c` in the tree; `scripts/check-no-binaries.sh`
  refuses a tracked binary.

## Commit messages

Write a single Conventional Commit line of **at most five words total**.
Count the `type(scope):` or `type:` prefix as one word, followed by one
to four words separated by whitespace. Omit the body and trailers. For squash
merges, use this format for the PR title and put details in the description.

For a breaking change, keep the release marker in the subject, as in
`feat(client)!: BREAKING CHANGE: retire aliases`.

Check a proposed message with
`bash scripts/check-commit-message.sh 'feat(client): unify browsing, add queries'`.
CI checks each non-merge commit in a pull request.

## Platforms

Linux and macOS only; releases build nothing else. Windows is supported
through WSL2 alone, which is Linux: no `windows` build tags or files, no
`runtime.GOOS == "windows"` branches or test skips, no native Windows handling.

## Benchmarks

Standalone benchmark runners, evaluation datasets, performance probes, and reports
belong on the `benchmarks` branch, never in changes destined for `main`. Keep
ordinary correctness and regression tests with production code; a Go `Benchmark`
function in a `*_test.go` file is one of those and stays. Preserve raw evidence
under ignored benchmark artifacts.

## Prompt and tool-description token budget

Everything under `plugins/prompt-source/` and every MCP tool description
(`client/cmd/demarkus-mcp`, `knowledge/internal/broker/gateway/mcp_tools_list.go`) is
paid in tokens on every session, invocation, or request. Write terse:
fragments, no filler, no rationale the step implies. Keep behavior intact,
nothing volatile, no em dashes. See `plugins/prompt-source/README.md`.

## Prompt procedures are edited whole

A skill or command template has no compiler. Never fix a review finding by
changing one sentence: read the whole step and the steps it hands off to,
rewrite the step, define every named state (`incomplete-dedup`,
`catalog-only`) once as terminal or carried forward and grep for every other
use, give every call in the step its failure line, then reread against the
skill's top-level rule. Repeated findings on one paragraph mean it was
patched, not rewritten.

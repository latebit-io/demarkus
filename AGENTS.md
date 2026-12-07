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
- Comments document, never justify. A comment says what a symbol, field or step
  does: inputs, outputs, errors, and the order, locking and concurrency a caller
  relies on. It never defends a design choice, argues against an alternative,
  answers a review, cites another project, or explains why the code is right;
  rationale goes in the PR, the commit message or an ADR. A comment is at most
  10 words, counting the whole block (`//`, `/* */`, `#` or `{{/* */}}`,
  trailing ones included); what does not fit goes in `docs/`. Not counted: tool
  directives (`//go:`, `//nolint`, `# shellcheck`, `# syntax=`), `// Output:`
  blocks in `_test.go` files, and `Code generated` files. A
  `//nolint:x // reason` reason counts and names what is suppressed. Rewrite a
  justifying or longer comment in any line you change; untouched code keeps its
  comments until touched. Move files with `git mv`, or the check treats them as
  new.
  `scripts/check-comment-length.sh` (pre-commit and CI) fails on a touched
  comment over 10 words in Go, TypeScript, JavaScript, scripts, configs and Helm
  templates; CodeRabbit's two comment checks cover justification and the rest.
  Locally it reads the working tree, not the index: restage before
  committing. CI checks the pull request merged into main.
- After each implementation, run tests and `bash pre-commit.sh`.
- Builds go to `<module>/bin/`: `make`, or `go build -o bin/<name>`. Never a bare
  `go build` of a main package or `go test -c` in the tree; `scripts/check-no-binaries.sh`
  refuses a tracked binary.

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

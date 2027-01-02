# Memory plugin eval suite

`make plugin-eval` runs `run.sh`: the shipped plugin is copied beside this
suite, prompts are regenerated, hooks run a working-tree `demarkus-plugin`, and
`claude plugin eval` judges each case. Paid, about $5.25 a full run (`--case <glob>`
runs one); results land in `results/` (ignored).

## Mocks are generated

The MCP server is mocked. `tools/evalmocks` renders the mocks from the code so
a case fails when the code lacks what the prompt expects, instead of passing
against a hand-written answer:

- `mocks/demarkus-memory/_tools.json` wraps the `demarkus-mcp` tools/list golden
  (`tools-host.json`).
- `steering-doc/prompt.md` carries the `demarkus-mcp` instructions golden
  (`instructions-host.txt`) as `append_system_prompt`: a mock sends no
  initialize result, so this is how the read contract reaches the agent.
- `recall-no-fit/prompt.md` is the `recall` MCP prompt as the server sends it
  (`prompt-recall.txt`), with the same instructions. Its `mark_lookup` mock is
  `type: agent`: the judge model copies one of two rendered answers, for a
  `match=body` call or any other, because a fixed mock cannot choose by input.
- `recall-no-fit-worlds/` is the same case for the knowledge gateway, mocked as
  a second server, `knowledge`. Prompt, tools and answers are goldens the
  gateway's own handlers write (`TestRecallNoFitGolden`).
- `recall-weak-lead/` and `recall-weak-noise/` ask it of the memory server with
  a body answer that matches nothing and ends in a `Weak leads` table. In the
  first, the second lead holds the answer and the agent must read and cite it;
  in the second, no lead is about the subject and none may be reported as if it
  were. Their `mark_explore` and `mark_fetch` mocks choose by url.
- Every other `mocks/demarkus-memory/<tool>.md`, suite or case level, is a
  `marktools` call over a fixture store that answers with the server's wire
  goldens (`protocol/wiretest/testdata`). The runner's frontmatter and
  `{{input.*}}` placeholders are declared in the table.

Edit the table in `tools/evalmocks/mocks.go`, then `cd tools && go run
./evalmocks write`. `go run ./evalmocks check` runs in pre-commit and in the
CI tools job, the one that also watches `client/**`, `protocol/**` and the
gateway goldens, and fails on a stale mock or a mock file the table does not
list. The doctor and curate reports are still hand-written, listed in
`handWritten`.

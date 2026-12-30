# Demarkus

**Project memory for AI agents, shared knowledge for teams.**

Your agent can see that the checkout service retries failed payments twice.
Can it tell you why you chose two retries, which incident led to that decision,
or what you agreed to test before raising the limit?

Demarkus gives your agents a project notebook. They can record decisions as
you work, look them up in a later chat, and point you to the original notes.
You can switch agents and keep the same notebook.

[Install Memory](https://www.demarkus.io/install/) · [Watch the demo](https://www.demarkus.io/memory/#demo) · [Browse the Demarkus project notebook](https://soul.demarkus.io)

> [!WARNING]
> **Beta.** Plugins, commands, and other components can change or disappear
> before 1.0. Pin a release for anything you depend on.

## Memory helps agents do better work

We put memory to the test in 435 coding agent runs and 346 blind code reviews.
On work that depended on earlier project decisions:

| | Without memory | With memory |
|---|---|---|
| Runs that passed every hidden test | 0 of 120 | **120 of 120** |
| Changes ready to merge | 0 of 100 | **100 of 120** |
| Corrections needed | 322 | **20** |

Approved work cost **44% less** and took **36% less time** with memory, across
five tasks that needed project knowledge.

[See the tests and the data](https://www.demarkus.io/blog/does-memory-help-coding-agents/)

<sub>December 2026, Claude Sonnet 5.6. The six tasks needed rules found only in the project's notes. On two tasks that didn't, both sides passed every run. Claude Opus 5.6 did the reviews.</sub>

## Start here

Choose your agent to install **Memory**. The plugin sets up a local notebook
on your computer. Agents using the same `~/.demarkus` directory can share it.

[Claude Code](https://www.demarkus.io/install/#claude-code) · [Codex](https://www.demarkus.io/install/#codex) · [Cursor](https://www.demarkus.io/install/#cursor) · [OpenCode](https://www.demarkus.io/install/#opencode) · [Antigravity](https://www.demarkus.io/install/#antigravity) · [pi](https://www.demarkus.io/install/#pi) · [Cowork](https://www.demarkus.io/install/#cowork)

### Try it in two chats

Start a chat in a test project with this request.

> Remember that we limit checkout to two payment retries. During the last
> outage, extra retries overloaded the payment provider. Before changing the
> limit, we agreed to run a load test.

In a fresh chat in the same project, ask about the proposed change.

> I want to increase payment retries to five. What did we decide about
> retries, and what should I check first? Show me the note.

Look for the two-retry limit, the reason behind it, and the load test.
Ask your agent to open the saved note so you can check its answer.

### Pick up work in another agent

At the end of a session, ask your agent to record which tests passed,
what failed, and where to resume. Then open the project in another agent
with Memory installed and ask it to continue from the last journal entry.

If the new agent can’t find the entry, check which notebook it’s using.
Run `/soul-status` in Claude Code or `$demarkus-memory:soul-status` in Codex.
See [troubleshooting](https://www.demarkus.io/troubleshooting/) for help.

## Join a knowledge base

[Install Knowledge and join your team](https://www.demarkus.io/knowledge/#join)
to let your agent consult shared decisions and procedures. You can also
try the public knowledge base at `https://knowledge.demarkus.io`.

For example, the retry limit might matter to everyone who integrates with
the payment provider. Ask your agent to find the decision in your notebook
and prepare it for the team. Use `/promote` in Claude Code or
`$demarkus-memory:promote` in Codex. Review the proposed note and its
destination before approving it.

### Browse Knowledge in a terminal

With the [command-line tools](https://www.demarkus.io/install/#binaries)
installed, sign in once and use either client.

```sh
system=https://knowledge.demarkus.io
demarkus knowledge login "$system"
demarkus knowledge worlds "$system"
demarkus knowledge search "$system" "payment retries"
demarkus-tui -knowledge "$system"
```

Select a world with Tab and Enter. In both Souls and Knowledge, press
`/` to search, `e` to browse files, `v` to see versions and `D` to compare
changes. Press `w` to return to worlds or Ctrl+O to choose another source.

For scripts, read one page with `demarkus -knowledge "$system" mark://payments/`
or extract JSON Lines across readable worlds with
`demarkus query -knowledge "$system" -all -history`. Add `-links` for
individual link changes. Knowledge access is read-only.
See [extract data for scripts](docs/site/client/index.md#extract-data-for-scripts)
and [terminal access](docs/site/tools/index.md#terminal-access).

## How it works

- **[Memory](https://www.demarkus.io/memory/)** stores decisions, lessons,
  and journal entries as versioned Markdown. You can trace how a decision
  changed over time.
- **[The graph](https://www.demarkus.io/graph/)** connects related notes.
  Your agent can look up the relevant section of a decision and follow
  its links to the incident report and test results.
- **[The Library](https://www.demarkus.io/library/)** lets people browse
  those same notes in a browser. Explore the [decisions and journals behind
  Demarkus](https://soul.demarkus.io).

## Hosting and development

- [Host a team knowledge base](https://www.demarkus.io/install/stack/) or
  [offer hosted memory](docs/site/tools/memory-broker.md).
- [Install the server or command-line tools](https://www.demarkus.io/install/#binaries).
- Explore the [agent plugins](plugins/), [Mark Protocol specification](docs/SPEC.md),
  and [design rationale](docs/DESIGN.md).

## Build from source

```bash
git clone https://github.com/latebit-io/demarkus.git
cd demarkus
make all   # protocol, server, client, tools, knowledge
```

Requires Go 1.27+. Binaries land in `server/bin/`, `client/bin/`, `tools/bin/`, and `knowledge/bin/`.

## Documentation

- [Website](https://www.demarkus.io/): memory, knowledge, graph, install guides
- [Docs](docs/index.md): operator and contributor reference
- [Glossary](docs/site/reference/glossary.md): one name per concept
- [Ecosystem](https://www.demarkus.io/ecosystem/): plugins, readers, and tools

## License

- Implementation: AGPL-3.0-only ([LICENSE](LICENSE))
- Agent plugins: MIT ([plugins/LICENSE](plugins/LICENSE))
- Protocol specification: CC0-1.0 ([LICENSE-PROTOCOL](LICENSE-PROTOCOL))

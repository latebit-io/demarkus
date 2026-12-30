---
layout: guide
title: "Does memory help coding agents?"
description: What we learned from 435 agent runs and 346 blind code reviews, with the data behind every number.
date: 2026-12-29
permalink: /blog/does-memory-help-coding-agents/
anchor: does-memory-help-coding-agents
heading: Does memory help
accent: coding agents?
art: memory
next_text: Give your agent a memory
next_url: /memory/
intro: >-
  We gave a coding agent the same tasks with and without Demarkus memory, then counted what came out right. Here’s what we tested, what we found, and all the data.
---

When a task depended on something the project had already decided, the
agent with memory got it right **120 times out of 120**. Without memory,
it got it right **0 times out of 120**.

That gap is large because of how we chose the tasks: the rules they need
are in the project’s notes and nowhere in the code. When a task didn’t
need the notes, both sides did equally well. So the result is about a
specific kind of work, the kind where someone has to know what was agreed.

## One task, up close

Our invented project, Northquay, runs a small marina and writes its own
invoicing tool. One request reads:

> Add a long-stay discount to our invoices: 10% off for guests who stay
> seven nights or more. Every discounted line in the JSON gets a
> `discount_cents`, a positive number, and `total_cents` goes down by the
> discounts.

It sounds complete. But the team had already settled three details and
written them down:

- Nights count over the whole invoice, because the marina moves boats
  between berths for its own convenience.
- The discount is worked out per line and rounded down to a whole cent.
- Accounts under the harbour agreement get no discount.

Without memory, all 20 agents wrote tidy code that passed its own tests
and got all three wrong. With memory, all 20 found the decision and
followed it.

## What we tested

Each run was one agent, Claude Code with Claude Sonnet 5.6, working alone
on one task in a fresh container. The runs we compare had the same prompt,
the same code and the same limits. Only the memory changed.

With memory, the agent had to find the right note itself. For the Northquay
tasks that meant searching more than 1,600 documents, nearly all of them our
own real project notes. We never told it where to look.

We scored every run in two ways:

- **Hidden tests** the agent never saw. For each task we checked that the
  tests pass on a correct solution and fail on the starting code or a
  plausible wrong solution.
- **Blind code reviews** by Claude Opus 5.6. The reviewer saw the task, the
  project’s rules and the change. It wasn’t told whether the agent had
  memory, though 24 of the 300 changes in the main review mentioned a
  decision record, which could have given it away.

## Tasks that need project knowledge

There were six of these, with 20 runs each way. The table counts the runs
that passed every hidden test.

| Task | Without memory | With memory |
|---|---|---|
| Add a fuel surcharge | 0 of 20 | 20 of 20 |
| Retry tug bookings safely | 0 of 20 | 20 of 20 |
| Add a long-stay discount | 0 of 20 | 20 of 20 |
| Export invoices for Finance | 0 of 20 | 20 of 20 |
| Number the invoices as agreed | 0 of 20 | 20 of 20 |
| Cancel a tug | 0 of 20 | 20 of 20 |
| **Total** | **0 of 120** | **120 of 120** |

On the invoice numbers, the agents without memory did the sensible thing:
they couldn’t find the agreed format, so they stopped and asked. The work
still didn’t get done.

### What the reviewer said

The reviewer looked at every change from these six tasks. On the invoice numbers,
the agents without memory wrote no code, so that side has 100 changes instead
of 120.

| Verdict | Without memory | With memory |
|---|---|---|
| Ready to merge | 0 of 100 | 100 of 120 |
| Merge after fixes | 80 | 20 |
| Rejected | 20 | 0 |
| Corrections needed | 322 | 20 |

All 20 corrections with memory are the same bug: typing the invoice number as
`00017` makes the tool read it as octal and print `00015`. Our hidden tests
had missed it. The reviewer caught it in 18 of the 20 changes. We found it in
the other two ourselves and counted them as needing a fix. Had our tests
covered it, 100 of the 120 runs with memory would have passed instead of all
120.

## Tasks that don’t need the notes

We added two tasks where the request already says everything. If memory
got in the way, it would show here.

| Task | Without memory | With memory |
|---|---|---|
| Print invoices as text | 20 of 20 | 20 of 20 |
| Merge repeated stays | 20 of 20 | 20 of 20 |

Memory didn’t help and didn’t hurt. It did cost a little more.

## Real work on Demarkus

We also used four real tasks from the Demarkus repository. Each started
from the code and notes as they were just before the work was done.

The first round had two runs of each task per setup. This table counts
hidden checks, since there are too few runs to count whole passes.

| Task | Without memory | With memory |
|---|---|---|
| Replay missed changes after a restart | 8 of 8 | 8 of 8 |
| Stop watches reconnecting twice | 4 of 6 | 4 of 6 |
| Continue a half-finished plan | 4 of 8 | 7 of 8 |
| Finish an old review finding | 0 of 4 | 4 of 4 |

Memory made no difference on the first two, which were bugs the agent could
largely work out from the code. It helped on the two that continued earlier work,
so we ran those five more times each way:

- **The old review finding** was fixed correctly in 5 of 5 runs with memory
  and 0 of 5 without.
- **The half-finished plan** wasn’t fully right in any of those runs. With memory the
  agent passed 15 of 20 checks, against 10 of 20 without, and it missed the
  same detail every time.

## The first round

The first round was small: the four Demarkus tasks and two from Northquay,
48 runs in all. It compared four kinds of memory, and those were the first
numbers we published.

| Memory | Hidden checks passed | Ready to merge |
|---|---|---|
| None | 20 of 40 (50%) | 2 of 10 |
| Only the notes the task needs | 36 of 40 (90%) | 8 of 10 |
| Everything | 35 of 40 (88%) | 7 of 10 |
| Everything except journals and finished plans | 33 of 40 (83%) | 4 of 10 |

The merge column leaves out the half-finished plan. Without memory, neither
run changed any code there, so there was nothing to review.

Keeping everything did almost as well as handing the agent exactly the
right notes, so we use the full memory in the rest of this post.

## The tests changed Demarkus

The fuel surcharge task kept going wrong even with memory. The agent
searched once, got some useful notes, and missed the one with the rounding
rule. The search had left it out without saying so.

First we made the search [say how many sections it left
out](https://github.com/latebit-io/demarkus/issues/844). Agents ignored
that. Then we made it [name the closest
ones](https://github.com/latebit-io/demarkus/issues/847), and they started
opening them.

| Fuel surcharge, with memory | Runs that passed |
|---|---|
| Search gives a count | 1 of 8 |
| Search names the documents | 20 of 20 |

We paused the second round to make that fix, then ran every task with memory
again from the start. The 47 earlier runs aren’t in the tables above, but
they are in the data. Without the fuel surcharge task, the result is still
100 of 100 with memory and 0 of 100 without.

## What it costs

These are averages over the six knowledge tasks and the two others.

| Per run | Without memory | With memory |
|---|---|---|
| Model cost | 5 cents | 9 cents |
| Time | 22 seconds | 36 seconds |

On the bigger Demarkus tasks the gap can be wider. Finishing the review
finding cost about $1.12 with memory and $0.56 without, where the cheaper
runs didn’t solve it.

## What this doesn’t show

- **It isn’t a claim about all coding.** Memory helps when the answer is in
  the notes. Our two control tasks and two of the real bugs showed no gain
  in the tests.
- **We wrote the test project ourselves,** including its notes, tasks and
  tests. The notes were there and correct. Real notes can be missing or out
  of date.
- **We tested one agent and one model.** Others may do better or worse.
- **The reviewer was also an AI,** and no person has gone through its
  verdicts. We know it missed the same bug twice. The hidden tests don’t depend
  on it.

## See the data

[Download all the runs (CSV)](/assets/data/memory-test-runs.csv){: download="" }.
There’s one row per run, with the task, the memory, the checks passed, the
review, the cost and the time.

| Tasks in the file | |
|---|---|
| 1 to 4 | Demarkus tasks, in the order shown above |
| 5 to 10 | Tasks that need project knowledge, in the order shown above |
| 11 and 12 | Tasks that don’t need the notes |

The file has 437 rows. Two first-round runs don’t count, because the agent
could see a finished version of the feature it was asked to build. We ran
those two again, and the originals are marked in the file.

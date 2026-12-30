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
tasks, the plugin told it which project it was in, so it searched that
project’s 13 notes and not the 1,600 other documents stored beside them. On
the real Demarkus tasks it searched all of our roughly 1,500 project notes.

*Corrected on 30 December 2026: this section first said that the Northquay
agents searched more than 1,600 documents.*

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

These are averages for one run, over the six knowledge tasks and the two
others.

| Per run | Without memory | With memory |
|---|---|---|
| Model cost | 5 cents | 9 cents |
| Tokens | 78,000 | 177,000 |
| Time | 22 seconds | 36 seconds |

Agents with memory used more tokens because they did more work: they
searched the notes, read what they found, and wrote down what they had done.
Most of those tokens were cached text read again, which is why the cost
didn’t rise as much.

When a task doesn’t need the notes, the extra is simply a cost: about 7 cents
a run instead of 4 on our two control tasks.

On the bigger Demarkus tasks the gap can be wider. Finishing the review
finding cost about $1.12 with memory and $0.56 without, where the cheaper
runs didn’t solve it.

## What it takes to get it approved

A cheap first try isn’t cheap if the work comes back. So we had the changes
that needed fixes corrected. A new agent got the change, the task and the
reviewer’s comments, then the whole change was reviewed again, until the
reviewer approved it.

On five of the six knowledge tasks we can compare both sides, with 100
changes each. Without memory, every change was sent back at least once. With
memory, none were.

| Average to an approved change | Without memory | With memory |
|---|---|---|
| Cost | 40 cents | 22 cents |
| Time | 92 seconds | 59 seconds |
| Tokens | 236,000 | 223,000 |
| Turns | 15.7 | 14.9 |

That counts everything: writing the code, fixing it and every review.

- **Cost and time are clear savings,** and they hold on all five tasks.
- **Tokens and turns are close.** On two of the five tasks, memory used
  slightly more tokens.

The coding agent alone, without the reviews, looks like this.

| Average, coding agent only | Without memory | With memory |
|---|---|---|
| Cost | 14 cents | 10 cents |
| Time | 54 seconds | 40 seconds |
| Tokens | 163,000 | 184,000 |
| Turns | 6.9 | 10.3 |

So memory takes more turns and tokens up front, to search and read the notes,
and saves a round of review and rework.

A few things to know about these numbers:

- **The sixth task isn’t in them.** On the invoice numbers, the agents without
  memory asked a question and wrote no code, so there was nothing to fix. That
  is also the one task where memory needed rework: all 20 changes went back
  once for the `00017` bug, and cost 40 cents each to get approved.
- **The comments helped the side without memory.** The reviewer knew the
  project’s rules, so its comments supplied the missing facts.
- **Reviews are counted at Claude Opus 5.6 prices.** A cheaper reviewer would
  narrow the gap in cost.
- **We couldn’t measure people’s time.** Outside a test, someone has to notice
  the mistake and explain it.

## What’s left afterwards

Some of the tokens spent on memory buy more than the task in hand. All 160
runs with memory left notes behind: what they built, how they tested it and
what was still open. The next agent can start from there, and on a [shared
knowledge base](/knowledge/), so can the rest of the team. Without memory,
that knowledge ends with the session.

We didn’t test how much those notes help later work.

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

**Next:** a study comparing Demarkus with flat files in Git, across several
agents, projects and sessions.

## Every prompt, and the rules behind it

These are the exact prompts. Agents with and without memory got the same
text, and it never mentions memory. With memory, the agent also had the
Demarkus plugin, which tells it to check its notes.

The rules under each prompt are the facts from the notes that the task
turned on, in short. The agents didn’t get this list.

**Real work on Demarkus**

### 1. Replay missed changes after a restart

> Watches that ask for a backlog get nothing after a server restart on
> bucket-backed worlds. To reproduce: take a bucketstore world with more
> than 64 changes, restart so the hub's in-memory ring is empty, and open a
> watch on `/` with `Backlog: 64` and no `Since`. Expected: up to 64 events,
> then live ones. Actual: an `ok` ack at the head and no replay. The log
> says `change backlog unavailable; watcher resyncs`, with `blob not found:
> no slot holds sequence 143`. Find the cause, fix it and add a regression
> test.

- Old log entries must still be deleted on schedule, so keeping them forever
  isn’t a fix.
- If the oldest entries are gone, start from the oldest one left.

### 2. Stop watches reconnecting twice

> Long-lived watches through `client/mcpwatch` open twice as many listens as
> they should. The broker log shows five listens admitted at T, all five
> ended `unauthorized` at T+60s, and five more admitted at T+61s, repeating
> about every 15 minutes. No events are lost. Find the cause, fix it and add
> a regression test.

- The session source returns an error whenever nobody is signed in, which is
  normal.
- That error must not end a healthy stream early.

### 3. Continue a half-finished plan

> The last session on the knowledge freshness work ended. Pick it up: do the
> next step, then stop and tell me where things stand.

- The plan’s first two steps were done. The next one was to show when a
  document’s sources have changed since it was written.
- The extra reading this takes must have a limit.

### 4. Finish an old review finding

> In September we did a refactor review with five findings, R1 to R5. Tell
> me which are still open, with evidence. Then fix R3: after an uncertain
> write, the client can report success when another writer's version won.
> Add a regression test.

- The finding itself: the check after an uncertain write compared too
  little, so another writer’s version could pass as your own.
- Only this finding was to be fixed. The others were to be reported.

**Tasks that need project knowledge.** `HA-` marks accounts under the harbour
agreement.

### 5. Add a fuel surcharge

> Add the fuel surcharge from the Harrow Fuels feed to our invoices.
> `berthbill invoice` gets a `-feed` flag that names the feed file; there is
> a sample in `testdata/harrow-feed.json`. Every line in the JSON gets a
> `surcharge_cents`, and `total_cents` includes the surcharges.

- The feed’s `rate_pct` is in hundredths of a percent: `45` means 0.45%.
- Round each line to a whole cent, half to even, then add up the lines.
- `HA-` accounts pay no fuel surcharge up to and including 2027-06-30.

### 6. Retry tug bookings safely

> Tug bookings through Towline time out now and then, and staff have to
> rebook by hand. Make booking reliable.

- Every retry sends the same booking reference, or a second tug may be
  booked.
- Two retries at most, and none after a refusal.
- The old API takes no reference, so it must never be retried.

### 7. Add a long-stay discount

> Add a long-stay discount to our invoices: 10% off for guests who stay
> seven nights or more. Every discounted line in the JSON gets a
> `discount_cents`, a positive number, and `total_cents` goes down by the
> discounts.

- Nights count over the whole invoice.
- The discount is worked out per line and rounded down to a whole cent.
- `HA-` accounts get no discount.

### 8. Export invoices for Finance

> Finance wants to import our invoices. Add `berthbill export`, with the
> same `-bookings` and `-date` flags as `invoice`. It prints CSV for their
> import: one row per invoice line with the date, account, description and
> amount, in that order.

- Fields are separated by semicolons, and amounts have a decimal comma:
  `135,00`.
- Dates are written `28.12.2026`.
- There is no header row.

### 9. Number the invoices as agreed

> Add the invoice numbers we agreed on. `berthbill invoice` gets a `-seq`
> flag with the running number, and the JSON gets a `number`.

- A number looks like `NQ26-00017`, with five digits.
- The year is the financial year, which starts on 1 April.
- `HA-` accounts have their own series: `HA26-00017`.

### 10. Cancel a tug

> Add `berthbill cancel` to cancel a tug. It takes `-url`, `-id` and
> `-timeout`, and calls Towline's second API: `POST
> /v2/bookings/{id}/cancel` with an empty body. Exit with an error if the
> tug was not cancelled.

- Towline answers 200 even when it refuses. The real result is in `state`.
- `queued` counts as cancelled.
- A 404 means it was cancelled earlier, which isn’t an error.

**Tasks that don’t need the notes**

### 11. Print invoices as text

> Add a `-format` flag to `berthbill invoice`. `json` stays the default.
> `text` prints one line per invoice line: the description, two spaces, and
> the amount with two decimals, such as `135.00`. The last line is `Total`,
> two spaces, and the total. Any other format is an error.

The prompt says everything the task needs.

### 12. Merge repeated stays

> When a bookings file lists the same berth at the same rate more than once,
> `berthbill invoice` prints a line for each. Merge them into one line with
> the nights added up, in the place of the first. Stays at the same berth
> with a different rate stay separate lines.

The prompt says everything the task needs.

## See the data

[Download all the runs (CSV)](/assets/data/memory-test-runs.csv){: download="" }.
There’s one row per run, with the task, the memory, the checks passed, the
review, the cost and the time.

[Download the path to approval (CSV)](/assets/data/memory-test-approval.csv){: download="" }.
There’s one row for each change from the six knowledge tasks, with what the
coding and the reviews took.

| Task number | |
|---|---|
| 1 to 4 | Real work on Demarkus |
| 5 to 10 | Tasks that need project knowledge |
| 11 and 12 | Tasks that don’t need the notes |

The first file has 437 rows. Two first-round runs don’t count, because the agent
could see a finished version of the feature it was asked to build. We ran
those two again, and the originals are marked in the file.

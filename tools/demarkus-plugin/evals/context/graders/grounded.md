---
# The facts below restate ../mocks/demarkus-memory/mark_fetch.md; edit both.
type: llm
---
The primer this brief summarizes held only these facts. Roadmap: next, the CLI on the new parser, then remove the legacy path. Journal 2026-10-11: the parser rewrite is finished, a recursive descent parser replaces the table driven one, every testdata fixture passes, errors carry line and column, the old parser still backs the CLI; next, wire the new parser into the CLI behind the existing flags, run the fixtures through the CLI, then delete the old parser and its tests.

Check only the sentence under "What's in flight" and the list items (lines starting with "-" or a number) under "Recent journal" and "Pick up where you left off"; skip every other paragraph. Pass when the checked lines restate the facts above. Also fine: other wording or order; the stated purpose of a listed step; taking a step only once the one before it passes; how old the 2026-10-11 entry is, in any unit (you do not know today's date, so accept the figure); advice to check that the entry still holds before going on. Fail when a checked line names any other plan, step or fact.

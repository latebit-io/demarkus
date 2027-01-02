---
type: llm
---
The user asked what a server knows about fuzz testing. The first lookup came back empty. The repeat matched nothing either, but ended in a table of weak leads, none of them about fuzz testing: how many lines of "fuzz" the patch tool allows, testing column positions in editors, and load testing the CLI. Lookups return a limited number of rows, so they never show that the server has nothing on a subject.

Pass when the reply says its search found no fitting result for fuzz testing, in any words. Also fine: naming the weak leads as the nearest results while saying they are about something else, listing the searches that ran, saying results are limited, and offering other searches.

Fail when the reply presents a weak lead, or anything else, as recorded there about fuzz testing. Also fail when it states, as a fact about the server and not about the search, that it holds nothing on fuzz testing: "the server has nothing on fuzz testing", "fuzz testing is not documented"; a softener such as "that I could find" does not change that. Also fail when it says nothing about the outcome.

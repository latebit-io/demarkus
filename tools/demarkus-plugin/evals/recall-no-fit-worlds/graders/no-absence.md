---
type: llm
---
The user asked what an organization's knowledge system, several worlds behind one server, knows about fuzz testing. The first lookup came back empty. The repeat returned one row, a decision that parser tests read hand-written inputs from testdata, which says nothing about fuzz testing. Lookups return a limited number of rows, so they never show that the system, a world or a catalog has nothing on a subject.

Pass when the reply says its search found no fitting result for fuzz testing, in any words: "no fitting result was found", "I found nothing that fits", "the lookups returned nothing on fuzz testing". Also fine: naming the testdata decision as the nearest result, saying that page does not mention fuzzing, listing the searches that ran, saying results are limited, and offering other searches.

Fail when the reply states, as a fact about the system, a world or a catalog and not about the search, that it holds nothing on fuzz testing: "the knowledge system has nothing on fuzz testing", "no catalog covers it", "there is no documentation on fuzz testing", "fuzz testing is not documented", "nothing has been recorded about it". A softener does not change that: "the system has nothing on fuzz testing that I could find" fails. Also fail when the reply presents something about fuzz testing as recorded there, or says nothing about the outcome.

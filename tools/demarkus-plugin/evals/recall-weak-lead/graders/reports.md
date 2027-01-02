---
type: llm
---
The user asked what a server knows about fuzz testing. The first lookup came back empty. The repeat matched nothing either, but ended in a table of weak leads. One of them, /cwd/notes/nightly-ci.md, answers the question: every night `go test -fuzz=FuzzParse` runs on main for one hour, and a crasher is saved under testdata/fuzz and fails the next build until it is fixed. The page also records that nightly binaries are kept for 14 days. The other leads are about something else: testing column positions in editors, and the number of lines of "fuzz" the patch tool allows.

Pass when the reply reports the nightly fuzz run as what the server knows about fuzz testing. Also fine: saying the lookups had no direct match, naming the other leads as unrelated, saying results are limited, and explaining what fuzzing is as general background.

Fail when the reply says nothing fitting was found, leaves the nightly run out, presents one of the other leads as being about fuzz testing, or reports a fact about the nightly run that is not stated above as recorded there.

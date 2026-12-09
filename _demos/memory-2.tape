Output "out/memory-2.mp4"
Source "head.tape"

Hide
Type "source ./env.sh && clear"
Enter
Sleep 1s
Show
Type "# the next day, a fresh session"
Enter
Sleep 1s
Type "claude"
Enter
Wait+Screen@60s /SessionStart/
Sleep 2s
Type "We're adding refunds next. Anything from past bugs I should know first? Keep it short."
Sleep 1s
Enter
Wait+Screen@300s /done \d+:\d+/
Sleep 8s
Hide
Ctrl+C
Sleep 1s
Ctrl+C
Sleep 2s

Output "out/memory-1.mp4"
Source "head.tape"

Hide
Type "source ./env.sh && claude"
Enter
Sleep 6s
Down
Enter
Wait+Screen@60s /for shortcuts/
Sleep 2s
Type "/exit"
Enter
Sleep 3s
Type "clear"
Enter
Sleep 1s
Show
Type "claude"
Enter
Wait+Screen@60s /SessionStart/
Sleep 2s
Type "Customers got charged twice when the bank timed out and we retried. Fix charge() so a retry can't double-charge."
Sleep 1s
Enter
Wait+Screen@300s /done \d+:\d+/
Sleep 6s
Hide
Ctrl+C
Sleep 1s
Ctrl+C
Sleep 2s

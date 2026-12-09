Output "out/promote.mp4"
Source "head.tape"

Hide
Type "export DEMO_KNOWLEDGE=1 && source ./env.sh && clear"
Enter
Sleep 1s
Show
Type "claude"
Enter
Wait+Screen@60s /SessionStart/
Sleep 2s
Type "/demarkus-memory:promote /payments/adr/0001-idempotency-key-on-charge-retries.md to the latebit world"
Sleep 1s
Enter
Wait+Screen@300s /Enter to select/
Sleep 6s
Screenshot "out/promote-gate.png"
Enter
Wait+Screen@300s /done \d+:\d+/
Sleep 7s
Hide
Ctrl+C
Sleep 1s
Ctrl+C
Sleep 1s

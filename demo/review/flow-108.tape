# A run in the flow at 108 × 44, every state it passes through caught:
# watch with nothing running, a plan live and at its question, an apply
# that needs no approval live, Ctrl-C's question, Esc back, the detach, and
# watch joining the run and following it to its close. Paper's cell, so
# the screenshots compare with the frames.
Source "demo/look.tape"
Set FontSize 15
Set WindowBar Colorful
Set WindowBarSize 30
Set Width 1037
Set Height 952

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'clear' Enter
Wait
Show

Type 'terrace watch' Enter
Wait+Screen /waiting for the next run/
Sleep 2s
Screenshot "demo/out/review/flow-108/01-idle.png"
Sleep 1s
Ctrl+C
Wait

Type 'TERRACE_DEMO_SLOW=4 terrace plan acme-prod/production' Enter
Wait+Screen /planned/
Sleep 1s
Screenshot "demo/out/review/flow-108/02-plan-live.png"
Sleep 1s
Wait@3m
Screenshot "demo/out/review/flow-108/03-plan-waits.png"
Sleep 1s

Type 'clear' Enter
Wait
Type 'TERRACE_DEMO_SLOW=15 terrace apply acme-staging/staging' Enter
Wait+Screen /applied/
Sleep 1s
Screenshot "demo/out/review/flow-108/04-apply-live.png"
Sleep 1s
Ctrl+C
Sleep 1s
Screenshot "demo/out/review/flow-108/05-ctrlc.png"
Sleep 1s
Escape
Sleep 1s
Screenshot "demo/out/review/flow-108/06-esc.png"
Sleep 1s
Ctrl+C
Sleep 500ms
Type 'd'
Wait
Screenshot "demo/out/review/flow-108/07-detached.png"
Sleep 1s

Type 'clear' Enter
Wait
Type 'terrace watch' Enter
Sleep 2s
Screenshot "demo/out/review/flow-108/08-watch-join.png"
Sleep 1s
Wait+Screen@3m /waiting for the next run/
Sleep 1s
Screenshot "demo/out/review/flow-108/09-watch-close.png"
Sleep 1s
Ctrl+C
Wait

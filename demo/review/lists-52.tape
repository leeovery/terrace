# runs and accounts at 52 × 40: runs with none today, in a world that
# has run nothing; an apply left waiting at its question, detached,
# then runs with it; and accounts. Paper's cell, so the screenshots
# compare with the frames.
Source "demo/look.tape"
Set FontSize 15
Set WindowBar Colorful
Set WindowBarSize 30
Set Width 533
Set Height 872

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'clear' Enter
Wait
Show

Type 'terrace runs' Enter
Wait
Sleep 1s
Screenshot "demo/out/review/lists-52/01-runs-empty.png"

Type 'clear' Enter
Wait
Type 'terrace apply acme-shared/shared' Enter
Sleep 20s
Ctrl+C
Sleep 1s
Type 'd'
Wait
Type 'clear' Enter
Wait
Type 'terrace runs' Enter
Wait
Sleep 1s
Screenshot "demo/out/review/lists-52/02-runs.png"

Type 'clear' Enter
Wait
Type 'terrace accounts' Enter
Wait@3m
Sleep 1s
Screenshot "demo/out/review/lists-52/03-accounts.png"
Sleep 1s

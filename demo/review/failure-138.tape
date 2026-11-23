# A failed apply in the flow at 138 × 30: an apply that replaces, its
# api/database made to fail, through its summary and a to the delete
# sign-in, which the demo's stand-in answers a few seconds on, then the
# apply, live as api/database fails and the units after it don't run, and
# the close. Paper's cell, so the screenshots compare with the frames.
Source "demo/look.tape"
Set FontSize 15
Set WindowBar Colorful
Set WindowBarSize 30
Set Width 1307
Set Height 672

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'clear' Enter
Wait
Show

Type 'TERRACE_DEMO_SLOW=3 TERRACE_DEMO_FAIL=1 terrace apply acme-prod/production' Enter
Sleep 30s
Screenshot "demo/out/review/failure-138/01-summary-signin.png"
Type 'a'
Sleep 2s
Screenshot "demo/out/review/failure-138/02-signing-in.png"
Sleep 4s
Screenshot "demo/out/review/failure-138/03-signed-in.png"
Wait@3m
Sleep 1s
Screenshot "demo/out/review/failure-138/04-failed.png"
Sleep 1s

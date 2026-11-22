# The summary and its questions in the flow at 138 × 30: a click-only apply
# from its plan through its summary, a, the apply, to its close; a plan's
# offer, taken; and an apply that replaces, through its summary and a to
# the delete sign-in, which the demo's stand-in answers a few seconds on,
# then the apply, round 2's click alone while the sign-in's keys live, and
# the close. Paper's cell, so the screenshots compare with the frames. vhs's
# screen match reads the window's first rows, so it never sees a summary
# once the output runs past them: the tape sleeps at each question, and
# waits for the prompt where a command ends.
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

Type 'TERRACE_DEMO_SLOW=3 terrace apply acme-shared/shared' Enter
Wait+Screen /planned/
Sleep 1s
Screenshot "demo/out/review/tour-138/01-plan-live.png"
Sleep 20s
Screenshot "demo/out/review/tour-138/02-summary-click.png"
Enter
Sleep 1s
Type 'a'
Wait@3m
Sleep 1s
Screenshot "demo/out/review/tour-138/03-done.png"
Sleep 1s

Type 'clear' Enter
Wait
Type 'terrace plan acme-staging/staging' Enter
Sleep 15s
Screenshot "demo/out/review/tour-138/04-plan-offer.png"
Type 'a'
Wait@3m
Sleep 1s
Screenshot "demo/out/review/tour-138/05-offer-taken.png"
Sleep 1s

Type 'clear' Enter
Wait
Type 'TERRACE_DEMO_SLOW=3 terrace apply acme-prod/production' Enter
Sleep 30s
Screenshot "demo/out/review/tour-138/06-summary-signin.png"
Type 'a'
Sleep 2s
Screenshot "demo/out/review/tour-138/07-signing-in.png"
Sleep 4s
Screenshot "demo/out/review/tour-138/08-signed-in.png"
Sleep 25s
Screenshot "demo/out/review/tour-138/09-round-2.png"
Type 'a'
Wait@3m
Sleep 1s
Screenshot "demo/out/review/tour-138/10-done.png"
Sleep 1s

# art: clip
# tour: the clip that leads the README. terrace apply acme-prod/production
# at 108 × 30 in a world applied: its units planning, the round's plan
# and its question, a, the delete sign-in, which the demo's stand-in
# answers a few seconds on, the apply, round 2's plan and its question,
# a again, and the close. vhs's screen match reads the window's first
# rows, so it never sees a plan once the output runs past them: the tape
# sleeps at each question, and waits for the prompt once the run ends.
Source "demo/look.tape"
Set Height 1072
Output "demo/out/tour/"

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'export TERRACE_DEMO_SLOW=1 && clear' Enter
Wait
Show

Type 'terrace apply acme-prod/production' Enter
Sleep 14s
Type 'a'
Sleep 22s
Type 'a'
Wait@3m
Sleep 4s

# art: clip
# signin: the delete sign-in at 108 × 30. An apply of acme-prod/production
# that replaces its database, started out of sight and shown from its
# question: a, then the sign-in's link and code in the person's own
# terminal, which the demo's stand-in answers a few seconds on, and the
# apply as it begins.
Source "demo/look.tape"
Set Height 1072
Output "demo/out/signin/"

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type `printf '{"signin_after_seconds":6}' >"$HOME/.aws/terrace-demo.json" && clear` Enter
Wait
Type 'TERRACE_DEMO_SLOW=2 terrace apply acme-prod/production' Enter
Sleep 30s
Show

Sleep 3s
Type 'a'
Sleep 14s

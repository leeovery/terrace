# art: clip
# signin: the delete sign-in at 108 × 30. An apply of acme-prod/production
# that replaces its database, started out of sight and shown from its
# question: a, then the sign-in's link and code in the person's own
# terminal, which the demo's stand-in answers a few seconds on, and the
# apply as it begins.
# vhs's screen match reads the buffer's first rows, so it never sees the
# question or the sign-in once the plan has run past them: the tape
# sleeps until the question, and through the sign-in, then matches the
# run's title, which only a real run prints. The clip ends with the
# apply under way, so there's no prompt to wait for.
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
Wait+Screen /terrace  apply acme-prod\/production +[a-z0-9]{4}/

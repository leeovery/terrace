# art: still
# failure: an apply of acme-prod/production at 108 × 40 with the failure
# switch on, approved and signed in out of sight, then shown as its close
# settles: api/database failed with OpenTofu's words, what needed it not
# run, and the next steps.
Source "demo/look.tape"
Set Height 1412
Output "demo/out/failure/"

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'clear' Enter
Wait
Type 'TERRACE_DEMO_FAIL=1 terrace apply acme-prod/production' Enter
Sleep 20s
Type 'a'
Show

Wait@3m
Sleep 3s

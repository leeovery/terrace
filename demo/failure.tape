# art: still
# failure: an apply of acme-prod's api/database at 108 × 95 with the
# failure switch on, approved and signed in out of sight, then its close
# as it settles: api/database failed with OpenTofu's words, and the next
# steps. One unit, so its command and title stay in the still, and its
# failure falls within the rows vhs's screen match reads.
Source "demo/look.tape"
Set Height 3282
Output "demo/out/failure/"

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'export TERRACE_DEMO_FAIL=1 && clear' Enter
Wait
Type 'terrace apply acme-prod/production/api/eu-west-1/database' Enter
Sleep 15s
Type 'a'
Show

Wait@3m
Wait+Screen /Error: local-exec provisioner error/
Sleep 3s

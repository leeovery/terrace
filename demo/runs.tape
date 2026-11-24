# art: still
# runs: terrace runs at 108 × 16, after a day's runs out of sight: an
# apply of acme-shared/shared applied, the agent's plan of
# acme-staging/staging, started with --json and no terminal, whose offer
# stands, and an apply of acme-prod/production left waiting at its
# question, detached.
Source "demo/look.tape"
Set Height 596
Output "demo/out/runs/"

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'terrace apply acme-shared/shared' Enter
Sleep 15s
Type 'a'
Wait@3m
Type 'terrace plan acme-staging/staging --json </dev/null >/dev/null && sleep 20' Enter
Wait@1m
Type 'terrace apply acme-prod/production' Enter
Sleep 20s
Ctrl+C
Sleep 1s
Type 'd'
Wait@1m
Type 'clear' Enter
Wait
Show

Type 'terrace runs' Enter
Wait+Screen /3 runs today/
Sleep 3s

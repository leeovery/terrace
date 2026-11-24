# art: still
# runs: terrace runs at 108 × 16, after a day's runs out of sight: an
# apply of acme-shared/shared applied, a plan of acme-staging/staging
# whose offer stands, and an apply of acme-prod/production left waiting
# at its question, detached.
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
Type 'terrace plan acme-staging/staging' Enter
Sleep 15s
Type 'q'
Wait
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
Wait
Sleep 3s

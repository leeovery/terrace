# art: still
# home: terrace at 108 × 24, in a world applied, with an apply of
# acme-shared/shared left waiting at its question, detached, so home
# shows a run waiting above its columns. At 24 rows, recent runs have no
# room under them, as home-108x24 has none.
Source "demo/look.tape"
Output "demo/out/home/"

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'terrace apply acme-shared/shared' Enter
Sleep 20s
Ctrl+C
Sleep 1s
Type 'd'
Wait@1m
Type 'clear' Enter
Wait
Show

Type 'terrace' Enter
Wait+Screen@2m /↑↓ move/
Sleep 3s

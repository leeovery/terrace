# home at 173 × 53, in a world applied, with an apply of
# acme-shared/shared left waiting at its question, detached: home as it
# opens; out to the folders, down to api and into its units; the search
# for "data"; and q, the terminal as it was. Paper's cell, so the
# screenshots compare with the frames.
Source "demo/look.tape"
Set FontSize 15
Set WindowBar Colorful
Set WindowBarSize 30
Set Width 1622
Set Height 1132

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'terrace apply acme-shared/shared' Enter
Sleep 20s
Ctrl+C
Sleep 1s
Type 'd'
Wait
Type 'clear' Enter
Wait
Show

Type 'terrace' Enter
Wait+Screen@2m /↑↓ move/
Sleep 3s
Screenshot "demo/out/review/home-173x53/01-home.png"
Sleep 1s

Left
Down
Right
Sleep 1s
Screenshot "demo/out/review/home-173x53/02-api.png"
Sleep 1s

Type '/data'
Sleep 1s
Screenshot "demo/out/review/home-173x53/03-search.png"
Sleep 1s

Escape
Sleep 1s
Type 'q'
Wait
Sleep 1s
Screenshot "demo/out/review/home-173x53/04-left.png"
Sleep 1s

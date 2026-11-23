# show at 108 × 80, after the tour's first apply: a click-only apply of
# acme-shared/shared, approved and applied out of sight, then show of
# that run as its view settled it, of one unit, and of one resource, the
# one a move names. Paper's cell, so the screenshots compare with the
# frames; 80 rows, so the whole run shows in one still.
Source "demo/look.tape"
Set FontSize 15
Set WindowBar Colorful
Set WindowBarSize 30
Set Width 1037
Set Height 1672

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'terrace apply acme-shared/shared' Enter
Sleep 15s
Type 'a'
Wait@3m
Type `K="$(terrace runs --json | sed -n 's/^ *"code": "\(.*\)",$/\1/p' | head -n 1)"` Enter
Wait
Type 'clear' Enter
Wait
Show

Type 'terrace show $K' Enter
Wait
Sleep 1s
Screenshot "demo/out/review/show-108/01-run.png"
Sleep 1s

Type 'clear' Enter
Wait
Type 'terrace show $K iam/sso' Enter
Wait
Sleep 1s
Screenshot "demo/out/review/show-108/02-unit.png"
Sleep 1s

Type 'clear' Enter
Wait
Type 'terrace show $K terraform_data.read_only' Enter
Wait
Sleep 1s
Screenshot "demo/out/review/show-108/03-resource.png"
Sleep 1s

Type 'clear' Enter
Wait
Type 'terrace show $K terraform_data.lifecycle_policy' Enter
Wait
Sleep 1s
Screenshot "demo/out/review/show-108/04-resource.png"
Sleep 1s

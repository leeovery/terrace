# art: still
# show: terrace show at 108 × 60 of a click-only apply of
# acme-shared/shared, approved and applied out of sight: the run as its
# view settled it, its plan in OpenTofu's words, the apply and the close.
Source "demo/look.tape"
Set Height 2092
Output "demo/out/show/"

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
Sleep 3s

# art: still
# show: terrace show at 108 × 45 of a click-only apply of acme-shared's
# ecr/repos, approved and applied out of sight: the run as its view
# settled it, its plan in OpenTofu's words, the apply and the close. One
# unit, so the whole run fits the still.
Source "demo/look.tape"
Set Height 1582
Output "demo/out/show/"

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type 'terrace apply acme-shared/shared/ecr/eu-west-1/repos' Enter
Sleep 12s
Type 'a'
Wait@3m
Type `K="$(terrace runs --json | sed -n 's/^ *"code": "\(.*\)",$/\1/p' | head -n 1)"` Enter
Wait
Type 'clear; history -s "terrace show $K"' Enter
Wait
Show

Up
Enter
Wait
Wait+Screen /terrace  apply acme-shared\/shared\/ecr/
Sleep 3s

# art: still
# accounts: terrace accounts at 108 × 20, the stand-in set out of sight so
# acme-prod's everyday credentials can delete, raising the write-access
# warning, and acme-shared's everyday sign-in has expired, giving its
# login command.
Source "demo/look.tape"
Set Height 732
Output "demo/out/accounts/"

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type `printf '{"can_delete":["111122223333"],"signed_out":["acme-shared"]}' >"$HOME/.aws/terrace-demo.json" && clear` Enter
Wait
Show

Type 'terrace accounts' Enter
Wait+Screen@3m /acme-staging-delete/
Sleep 3s

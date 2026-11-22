# The delete sign-in in the flow at 138 × 30: an apply that replaces,
# through its summary and a to the sign-in, which the demo's stand-in
# answers as a wrong user can, approving nothing; Ctrl-C's question there,
# and the detach, which leaves the run waiting for the sign-in; then watch
# joining it, starting a sign-in of its own, which the stand-in approves a
# few seconds on, the apply, round 2's click alone while the sign-in's keys
# live, and the close. The stand-in's answer is set out of sight, in its
# HOME/.aws/terrace-demo.json. Paper's cell, so the screenshots compare
# with the frames.
Source "demo/look.tape"
Set FontSize 15
Set WindowBar Colorful
Set WindowBarSize 30
Set Width 1307
Set Height 672

Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait@10m
Type `printf '{"signin_ends":"wrong_user","signin_after_seconds":6}' >"$HOME/.aws/terrace-demo.json"` Enter
Wait
Type 'clear' Enter
Wait
Show

Type 'TERRACE_DEMO_SLOW=3 terrace apply acme-prod/production' Enter
Sleep 30s
Screenshot "demo/out/review/signin-138/01-summary-signin.png"
Type 'a'
Sleep 2s
Screenshot "demo/out/review/signin-138/02-signing-in.png"
Sleep 6s
Screenshot "demo/out/review/signin-138/03-wrong-user.png"
Sleep 1s
Ctrl+C
Sleep 1s
Screenshot "demo/out/review/signin-138/04-ctrlc.png"
Type 'd'
Wait
Sleep 1s
Screenshot "demo/out/review/signin-138/05-detached-waiting.png"
Sleep 1s

Hide
Type `rm "$HOME/.aws/terrace-demo.json" && clear` Enter
Wait
Show
Type 'terrace watch' Enter
Sleep 2s
Screenshot "demo/out/review/signin-138/06-watch-signing-in.png"
Sleep 4s
Screenshot "demo/out/review/signin-138/07-signed-in.png"
Sleep 25s
Screenshot "demo/out/review/signin-138/08-round-2.png"
Type 'a'
Sleep 15s
Screenshot "demo/out/review/signin-138/09-done.png"
Sleep 1s
Ctrl+C
Wait

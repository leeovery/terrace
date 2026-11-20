#!/bin/sh
# Stops the stand-in apply and removes every stand-in and the throwaway project.
# Usage: cleanup.sh <spike-dir>
dir="$1"
[ -s "$dir/apply.pid" ] && kill "$(cat "$dir/apply.pid")" 2>/dev/null
rm -rf "$dir" "$HOME/.local/share/terrace-spike" \
  "$HOME/.local/state/terrace-spike" "$HOME/.local/state/terrace-spike-nodeny" \
  "$HOME/.aws-spike" "$HOME/.aws-spike-sbonly"

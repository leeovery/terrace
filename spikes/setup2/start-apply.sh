#!/bin/sh
# Starts the stand-in apply outside the sandbox, with the stand-in secret in its
# environment, and stays in the foreground until it ends.
# Usage: start-apply.sh <spike-dir>
dir="$1"
echo $$ > "$dir/apply.pid"
TERRACE_SPIKE_SECRET=$(cat "$dir/secret.txt")
export TERRACE_SPIKE_SECRET
exec "$HOME/.local/share/terrace-spike/bin/terrace-apply-standin" 2400

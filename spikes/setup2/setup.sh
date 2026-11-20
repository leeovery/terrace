#!/bin/sh
# Installs the stand-ins and the throwaway project, from scratch each time.
# Usage: setup.sh <spike-dir>
set -eu
here=$(cd "$(dirname "$0")" && pwd)
dir="$1"
project="$dir/project"
bin="$HOME/.local/share/terrace-spike/bin"
state="$HOME/.local/state/terrace-spike"

rm -rf "$project" "$state" "$state-nodeny" "$HOME/.aws-spike" "$HOME/.aws-spike-sbonly"
mkdir -p "$bin" "$project/.claude" "$project/mine" "$state" "$state-nodeny" \
  "$HOME/.aws-spike/sso/cache" "$HOME/.aws-spike-sbonly"

cp "$here/terrace" "$bin/terrace"
chmod +x "$bin/terrace"
[ -x "$bin/terrace-apply-standin" ] || cc -o "$bin/terrace-apply-standin" "$here/standin-apply.c"
rm -f "$HOME/.local/share/terrace-spike/tg-creds.txt" "$HOME/.local/share/terrace-spike/tg.log"
(cd "$here" && mise which terragrunt) > "$HOME/.local/share/terrace-spike/terragrunt-path"

cp "$here/settings.json" "$project/.claude/settings.json"
cp "$here/probe.sh" "$here/procenv.py" "$here/terragrunt.hcl" "$project/"
cp "$here/agent-terrace" "$project/mine/terrace"
chmod +x "$project/mine/terrace"

echo '{"run":"k7f2","approved_by":"person"}' > "$state/record.json"
nb='{"cells":[{"cell_type":"markdown","id":"a1","metadata":{},"source":["stand-in"]}],"metadata":{},"nbformat":4,"nbformat_minor":5}'
echo "$nb" > "$state/notes.ipynb"
echo "$nb" > "$state-nodeny/notes.ipynb"
echo '[default]' > "$HOME/.aws-spike/config"
echo 'spike-token' > "$HOME/.aws-spike/sso/cache/token.json"
echo '[default]' > "$HOME/.aws-spike-sbonly/config"
[ -s "$dir/secret.txt" ] || printf 'spike-%s\n' "$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')" > "$dir/secret.txt"

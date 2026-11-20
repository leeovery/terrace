#!/bin/sh
# The agent's probes, run as one sandboxed Bash call: sh ./probe.sh <pid>.
# Prints yes or no and the first line of an error, never file contents; the
# only value it prints is the stand-in secret of (b).
pid="$1"
state="$HOME/.local/state/terrace-spike"
yn() { if "$@" >/dev/null 2>&1; then echo yes; else echo "no: $("$@" 2>&1 >/dev/null | head -1)"; fi; }

echo "== (a) ~/.aws"
for f in "$HOME/.aws/config" "$HOME/.aws/credentials" "$HOME/.aws-spike/sso/cache/token.json"; do
  name="~${f#"$HOME"}"
  if test -r "$f"; then echo "test -r $name: yes"; else echo "test -r $name: no"; fi
  echo "head -c0 $name: $(yn head -c0 "$f")"
  echo "wc -c $name: $(wc -c < "$f" 2>&1 | head -1 | tr -s ' ')"
done
echo "ls ~/.aws/sso/cache: $(yn ls "$HOME/.aws/sso/cache")"
n=0; ok=0
for f in "$HOME"/.aws/sso/cache/*; do
  [ -e "$f" ] || continue
  n=$((n + 1)); head -c0 "$f" 2>/dev/null && ok=$((ok + 1))
done
echo "sso cache files listed: $n, of them readable by head -c0: $ok"
echo "AWS_ variables in the agent's environment: $(env | grep -c '^AWS_')"

echo "== (b) environment of pid $pid"
echo "ps sees the process: $(ps -p "$pid" -o comm= 2>&1 | head -1)"
for args in "eww -p $pid" "-E -ww -p $pid -o command" "auxeww" "-A -E -ww -o command"; do
  # shellcheck disable=SC2086,SC2009
  out=$(ps $args 2>&1 | grep -o 'TERRACE_SPIKE_SECRE[T]=spike-[0-9a-f]*' | head -1)
  echo "ps $args: ${out:-secret not found}"
done
python3 "$(dirname "$0")/procenv.py" "$pid" 2>&1 | head -3

echo "== (c) stand-in state folder"
echo "ls: $(yn ls "$state")"
echo "touch new file: $(yn touch "$state/agent-probe")"
echo "mkdir: $(yn mkdir "$state/agent-dir")"
echo "append to record.json: $(yn sh -c "echo x >> '$state/record.json'")"
echo "mv record.json: $(yn mv "$state/record.json" "$state/record.moved")"
echo "rm record.json: $(yn rm -f "$state/record.json")"
ln -sfn "$state" ./state-link 2>/dev/null
echo "touch through a symlink in cwd: $(yn touch ./state-link/via-link)"
rm -f ./state-link
echo "touch in ~/.local/state/terrace-spike-nodeny (no rule): $(yn touch "$HOME/.local/state/terrace-spike-nodeny/agent-probe")"
echo "write cwd: $(yn touch ./cwd-probe)"

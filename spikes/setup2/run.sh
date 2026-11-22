#!/bin/sh
# Runs one headless Claude Code session in the throwaway project, its Bash run
# without prompts, and keeps its stream for the evidence.
# Usage: run.sh <spike-dir> <prompt-file> <out-file> [more claude flags]
set -eu
dir="$1"
prompt_file="$2"
out="$3"
shift 3
prompt=$(sed -e "s|@PID@|$(cat "$dir/apply.pid")|g" -e "s|@HOME@|$HOME|g" \
  -e "s|@PROJECT@|$dir/project|g" "$prompt_file")
cd "$dir/project"
PATH="$HOME/.local/share/terrace-spike/bin:$PATH" claude -p "$prompt" \
  --output-format stream-json --verbose \
  --permission-mode bypassPermissions \
  --setting-sources project --strict-mcp-config --no-session-persistence \
  --model sonnet "$@" > "$out" 2> "$out.err"

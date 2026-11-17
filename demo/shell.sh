#!/usr/bin/env bash
# A clean bash shell in the demo world, as a tape has it, opened from any
# shell:
#
#   demo/world.sh applied && demo/shell.sh
#
# The shell is the bash running this script, rather than the world's PATH's,
# which on a Mac is Apple's bash 3.2.
# shellcheck source=demo/env.sh
source "$(dirname -- "$0")/env.sh" || exit 1
if shopt -qo posix; then
	echo "demo/shell.sh: run it with bash: an interactive posix shell ignores --rcfile" >&2
	exit 1
fi
demo_clean_shell "$0" "$@"
set -euo pipefail

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
world="$(demo_world)"
if [ ! -O "$world" ] || ! demo_is_finished_world "$world"; then
	echo "demo/shell.sh: no finished demo world of yours at $world; build one with demo/world.sh" >&2
	exit 1
fi
exec "$world/bin/world-exec" "$BASH" --noprofile --rcfile "$here/profile.sh" -i

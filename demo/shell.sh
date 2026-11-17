#!/usr/bin/env bash
# A clean bash shell in the demo world, as a tape has it, opened from any
# shell:
#
#   demo/world.sh applied && demo/shell.sh
set -euo pipefail
unset CDPATH

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
# shellcheck source=demo/env.sh
source "$here/env.sh"
world="$(demo_world)"
if [ ! -O "$world" ] || ! demo_is_finished_world "$world"; then
	echo "demo/shell.sh: no finished demo world of yours at $world; build one with demo/world.sh" >&2
	exit 1
fi
exec "$world/bin/world-exec" bash --noprofile --rcfile "$here/profile.sh" -i

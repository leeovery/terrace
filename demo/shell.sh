#!/usr/bin/env bash
# A bash shell in the demo world, as a tape has it, opened from any shell:
#
#   demo/world.sh applied && demo/shell.sh
set -euo pipefail
unset CDPATH

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
# shellcheck source=demo/env.sh
source "$here/env.sh"
world="$(demo_world)"
exec "$world/bin/world-exec" bash --noprofile --rcfile "$here/profile.sh" -i

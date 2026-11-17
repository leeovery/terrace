# shellcheck shell=bash
# The shell a tape records in, sourced once world.sh has built the world:
#
#   demo/world.sh applied && source demo/profile.sh
#
# The world's home, tools and git (env.sh), colour as Ghostty reports it, a
# bare prompt, and the estate as the working directory.
DEMO_WORLD="$(cd -P "${DEMO_WORLD:-/tmp/terrace-demo}" && pwd)" || return
export DEMO_WORLD
# shellcheck source=demo/env.sh
source "$(dirname "${BASH_SOURCE[0]}")/env.sh"
export COLORTERM=truecolor
PS1='❯ '
cd ~/infra || return
clear

# shellcheck shell=bash
# The shell a tape records in, sourced from bash once world.sh has built the
# world:
#
#   demo/world.sh applied && source demo/profile.sh
#
# Its environment becomes world-exec's, and nothing else: the world's own,
# with the demo's switches off until a tape turns one on. Then colour as
# Ghostty reports it, a bare prompt, and the estate as the working
# directory. From zsh or any other shell, demo/shell.sh opens one.
[ -n "${BASH_VERSION:-}" ] || {
	echo "demo/profile.sh: source it from bash, or run demo/shell.sh" >&2
	return 1
}
# shellcheck source=demo/env.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/env.sh" || return 1

demo_profile() {
	local world environment name line
	world="$(demo_world)" || return 1
	if ! demo_is_world "$world" || [ "$(demo_world_mode "$world")" = building ]; then
		echo "demo/profile.sh: no finished demo world at $world; build one with demo/world.sh" >&2
		return 1
	fi
	environment="$("$world/bin/world-exec" env)" || return 1
	for name in $(compgen -e); do
		unset "$name" 2>/dev/null
	done
	while IFS= read -r line; do
		export "${line?}"
	done <<<"$environment"
	for name in $(compgen -e); do
		case "$name" in
		TERRACE_DEMO_*) unset "$name" ;;
		esac
	done
	export COLORTERM=truecolor
	cd -- "$HOME/infra" || return 1
}

demo_profile || return 1
unset -f demo_profile
PS1='❯ '
clear

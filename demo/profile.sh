# shellcheck shell=bash
# The shell a tape records in, sourced from the bash vhs opens once world.sh
# has built the world:
#
#   demo/world.sh applied && source demo/profile.sh
#
# Its environment becomes world-exec's, and nothing else: the world's own,
# with the demo's switches off until a tape turns one on. What a bash
# startup file left goes too: aliases, functions and PROMPT_COMMAND, as
# Ubuntu's /etc/bash.bashrc sets them even under --rcfile. Then colour as
# Ghostty reports it, a bare prompt, and the estate as the working
# directory. A person opens a clean shell in the world with demo/shell.sh.
[ -n "${BASH_VERSION:-}" ] || {
	echo "demo/profile.sh: source it from bash, or run demo/shell.sh" >&2
	return 1
}
# shellcheck source=demo/env.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/env.sh" || return 1

demo_profile() {
	local world environment names name line
	world="$(demo_world)" || return 1
	if [ ! -O "$world" ] || ! demo_is_finished_world "$world"; then
		echo "demo/profile.sh: no finished demo world of yours at $world; build one with demo/world.sh" >&2
		return 1
	fi
	environment="$("$world/bin/world-exec" env)" || return 1
	names="$(compgen -e)"
	while IFS= read -r name; do
		unset "$name" 2>/dev/null
	done <<<"$names"
	while IFS= read -r line; do
		export "${line?}"
	done <<<"$environment"
	demo_switches_off
	export COLORTERM=truecolor
	cd -- "$HOME/infra" || return 1
}

# Unsets every function in this shell, this file's own among them.
demo_functions_off() {
	local names name
	names="$(compgen -A function)"
	while IFS= read -r name; do
		unset -f "$name"
	done <<<"$names"
}

demo_profile || return 1
unalias -a
unset PROMPT_COMMAND
demo_functions_off
PS1='❯ '
clear

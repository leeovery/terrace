#!/usr/bin/env bash
# A Claude Code session in a demo world of its own, for M3's done-when
# (spec 13.4.2): an applied world at /tmp/terrace-claude, set up with
# terrace claude, and Claude Code opened in its estate with the world's
# environment and the world's home, so none of the user's own Claude Code
# settings, hooks, plugins or MCP servers load, and nothing the session runs
# reaches the real AWS, git or terrace state.
#
# Claude Code's login lives in the world alone: /login in the session's first
# run keeps its credentials in the world's home, since the world's home sees
# no login keychain, and they go with the world.
#
# Usage:  demo/claude.sh          open the session, building the world first
#                                 where there's no applied one with terrace
#         demo/claude.sh new      build the world afresh, then open it
#         demo/claude.sh shell    a clean shell in the session's world
#
# DEMO_CLAUDE_WORLD moves the world: never DEMO_WORLD, so new can't empty
# the tapes' world. DEMO_CLAUDE names Claude Code's binary where it isn't
# the native install's, ~/.local/bin/claude.
# shellcheck source=demo/env.sh
source "$(dirname -- "$0")/env.sh" || exit 1
demo_clean_shell "$0" "$@"
set -euo pipefail

die() {
	echo "claude.sh: $*" >&2
	exit 1
}

usage() {
	echo "usage: demo/claude.sh [new | shell]" >&2
	exit 2
}
[ $# -le 1 ] || usage
case "${1:-}" in
"" | new | shell) action="${1:-open}" ;;
*) usage ;;
esac

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"

# Refuses a world path .claude.json can't take as written: one holding a "
# or a \.
plain_path() {
	case "$1" in
	*'"'* | *\\*) die "$1 holds a \" or a \\, which .claude.json can't take as written" ;;
	esac
}

DEMO_WORLD="${DEMO_CLAUDE_WORLD-/tmp/terrace-claude}"
[ -n "$DEMO_WORLD" ] || die "DEMO_CLAUDE_WORLD is set but empty"
plain_path "$DEMO_WORLD"
export DEMO_WORLD
unset DEMO_SKIP_BUILD

# Claude Code's own binary: DEMO_CLAUDE, or else the native install's.
# Never the PATH's, where a wrapper would bring the user's settings with it.
find_claude() {
	local claude="${DEMO_CLAUDE:-$HOME/.local/bin/claude}"
	[ -f "$claude" ] && [ -x "$claude" ] ||
		die "no Claude Code at $claude: install it natively, or set DEMO_CLAUDE to its binary"
	printf '%s\n' "$claude"
}

# Whether the folder at the physical path $1 holds a finished applied world
# with terrace in it.
applied_world() {
	[ -n "$1" ] && [ -O "$1" ] && demo_is_finished_world "$1" &&
		[ "$(sed -n 2p "$1/$demo_marker")" = applied ] && [ -x "$1/bin/terrace" ]
}

# The world's physical path, once it holds an applied world: built where it
# holds none, or where $1 is new.
ensure_world() {
	local world
	world="$(demo_world 2>/dev/null)" || world=""
	if [ "$1" = new ] || ! applied_world "$world"; then
		"$here/world.sh" applied >&2 || return 1
		world="$(demo_world)" || return 1
		applied_world "$world" || {
			echo "claude.sh: world.sh left no finished applied world at $world" >&2
			return 1
		}
	fi
	printf '%s\n' "$world"
}

# Readies the world's home for the session: Claude Code, $2, alone in a
# folder the session's PATH adds; the estate onboarded and trusted, which a
# new home would ask about at every build; and login shells' profiles that
# put the world's PATH back, which /etc/profile's path_helper puts behind
# the system's folders, Homebrew's among them. Claude Code builds its shell
# snapshot in a login shell, and runs commands in one where it has none. A
# world-exec that fails leaves the PATH as it was, never with an empty
# entry, which would name the current folder.
prepare_claude() {
	local world="$1" home="$1/home" profile file
	plain_path "$world"
	mkdir -p -- "$home/.claude-bin"
	ln -sfn -- "$2" "$home/.claude-bin/claude"
	[ -e "$home/.claude.json" ] ||
		printf '{"hasCompletedOnboarding": true, "projects": {"%s": {"hasTrustDialogAccepted": true}}}\n' \
			"$home/infra" >"$home/.claude.json"
	# shellcheck disable=SC2016 # expanded by the world's login shells
	profile='# demo/claude.sh: the world'\''s PATH, after /etc/profile'\''s path_helper.
p="$("${HOME%/home}/bin/world-exec" printenv PATH)" && PATH="$p:$HOME/.claude-bin" && export PATH
unset p'
	for file in .bash_profile .zprofile .profile; do
		printf '%s\n' "$profile" >"$home/$file"
	done
}

# What runs claude in the world: its folder on the PATH, bash as its shell,
# colour as Ghostty reports it, and no traffic but the model's.
# shellcheck disable=SC2016 # expanded by the world's shell
launch='export PATH="$PATH:$HOME/.claude-bin" SHELL=/bin/bash COLORTERM=truecolor CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
exec claude "$@"'

# Opens Claude Code in the world's estate, once it's set up, in this
# script's place.
open_session() {
	local claude world
	claude="$(find_claude)" || exit 1
	world="$(ensure_world "$1")" || die "no world to open the session in"
	prepare_claude "$world" "$claude"
	"$world/bin/world-exec" terrace claude </dev/null || die "terrace claude failed in $world"
	exec "$world/bin/world-exec" /bin/bash -c "$launch" claude
}

case "$action" in
open | new) open_session "$action" ;;
shell) exec "$here/shell.sh" ;;
esac

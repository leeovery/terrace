#!/usr/bin/env bash
# A Claude Code session in a demo world of its own, for M3's done-when
# (spec 13.4.2): an applied world at /tmp/terrace-claude, set up with
# terrace setup, and Claude Code opened in its estate with the world's
# environment and the world's home, so none of the user's own Claude Code
# settings, hooks, plugins or MCP servers load, and nothing the session runs
# reaches the real AWS, git or terrace state.
#
# Claude Code signs in with the long-lived token `claude setup-token` makes,
# kept in the login keychain under terrace-demo-claude-token: the world's
# home sees no login keychain, so a login made inside it would last only
# until the world is built again. The token reaches Claude Code on a
# descriptor (CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR), never in an
# environment or an argument.
#
# Usage:  demo/claude.sh          open the session, building the world first
#                                 where there's no applied one with terrace
#         demo/claude.sh new      build the world afresh, then open it
#         demo/claude.sh token    once: make the token in the world, and
#                                 keep it in the keychain
#         demo/claude.sh shell    a clean shell in the session's world
#
# DEMO_CLAUDE_WORLD moves the world: never DEMO_WORLD, so new can't empty
# the tapes' world. DEMO_CLAUDE names Claude Code's binary where it isn't
# the native install's, ~/.local/bin/claude. DEMO_CLAUDE_TOKEN_FILE, a file
# holding the token, stands in for the keychain, for check.sh.
# shellcheck source=demo/env.sh
source "$(dirname -- "$0")/env.sh" || exit 1
demo_clean_shell "$0" "$@"
set -euo pipefail

die() {
	echo "claude.sh: $*" >&2
	exit 1
}

case "$-" in
*x*) die "it handles a token, so it doesn't run traced" ;;
esac

usage() {
	echo "usage: demo/claude.sh [new | token | shell]" >&2
	exit 2
}
[ $# -le 1 ] || usage
case "${1:-}" in
"" | new | token | shell) action="${1:-open}" ;;
*) usage ;;
esac

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
token_item=terrace-demo-claude-token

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
# colour as Ghostty reports it, and no traffic but the model's; given
# --token first, the token on descriptor 3.
# shellcheck disable=SC2016 # expanded by the world's shell
launch='export PATH="$PATH:$HOME/.claude-bin" SHELL=/bin/bash COLORTERM=truecolor CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
if [ "${1:-}" = --token ]; then
	shift
	export CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR=3
fi
exec claude "$@"'

# The token, from DEMO_CLAUDE_TOKEN_FILE or the keychain, or nothing where
# the keychain holds none. A keychain that can't be read fails.
read_token() {
	local status=0 token
	if [ -n "${DEMO_CLAUDE_TOKEN_FILE:-}" ]; then
		token="$(cat -- "$DEMO_CLAUDE_TOKEN_FILE")" || return 1
		[ -n "$token" ] || {
			echo "claude.sh: DEMO_CLAUDE_TOKEN_FILE's $DEMO_CLAUDE_TOKEN_FILE holds no token" >&2
			return 1
		}
		printf '%s' "$token"
		return
	fi
	/usr/bin/security find-generic-password -s "$token_item" -w 2>/dev/null || status=$?
	case "$status" in
	0 | 44) ;; # 44: no such item
	*)
		echo "claude.sh: the login keychain can't be read (security exits $status): is it locked?" >&2
		return 1
		;;
	esac
}

# Why $1 doesn't look like a whole token as setup-token prints it, or
# nothing where it does.
token_fault() {
	case "$1" in
	"") echo "the clipboard is empty" ;;
	*[[:space:]]*) echo "that's in pieces: copy the token as one line" ;;
	sk-ant-oat01-*[!A-Za-z0-9_-]*) echo "that holds a character no token does" ;;
	sk-ant-oat01-*) [ "${#1}" -ge 80 ] || echo "that's too short to be the whole token" ;;
	*) echo "that isn't a token: one starts sk-ant-oat01-" ;;
	esac
}

# Refuses a terminal narrower than 120 columns: setup-token wraps the token
# at the terminal's width, where a copy of its first row could look whole.
wide_terminal() {
	local size cols
	size="$(stty size 2>/dev/null </dev/tty)" || die "can't tell the terminal's width: run it in a terminal"
	cols="${size#* }"
	case "$cols" in
	"" | *[!0-9]*) die "can't tell the terminal's width from stty's '$size'" ;;
	esac
	[ "$cols" -ge 120 ] ||
		die "the terminal is $cols columns wide, and setup-token wraps the token at its width: widen it to 120 or more and run demo/claude.sh token again"
}

# Runs claude setup-token in the world, so it writes nothing of the user's,
# then keeps the token copied from it, taken from the clipboard, which is
# cleared once read. security -i reads its command on stdin, so the token
# is never an argument another process can list.
store_token() {
	local claude world token fault
	claude="$(find_claude)" || exit 1
	wide_terminal
	world="$(ensure_world open)" || die "no world to make the token in"
	prepare_claude "$world" "$claude"
	"$world/bin/world-exec" /bin/bash -c "$launch" claude setup-token || die "claude setup-token failed"
	while :; do
		read -r -p "Copy the token it printed, then press Enter (Ctrl-D stops): " _ || {
			echo
			die "stopped: no token kept"
		}
		token="$(/usr/bin/pbpaste)"
		token="${token#"${token%%[![:space:]]*}"}"
		token="${token%"${token##*[![:space:]]}"}"
		fault="$(token_fault "$token")"
		[ -n "$fault" ] || break
		echo "$fault"
	done
	printf '' | /usr/bin/pbcopy
	printf 'add-generic-password -U -a "%s" -s "%s" -w "%s"\n' "$(id -un)" "$token_item" "$token" |
		/usr/bin/security -i || die "couldn't keep the token in the keychain"
	echo "kept in the login keychain as $token_item"
}

# Opens Claude Code in the world's estate, once it's set up, in this
# script's place, so no shell holds the token for the session's life.
open_session() {
	local claude token world
	claude="$(find_claude)" || exit 1
	token="$(read_token)" || exit 1
	[ -n "$token" ] || die "no token in the keychain: run demo/claude.sh token once"
	world="$(ensure_world "$1")" || die "no world to open the session in"
	prepare_claude "$world" "$claude"
	"$world/bin/world-exec" terrace setup </dev/null || die "terrace setup failed in $world"
	exec "$world/bin/world-exec" /bin/bash -c "$launch" claude --token 3< <(printf '%s' "$token")
}

case "$action" in
open | new) open_session "$action" ;;
token) store_token ;;
shell) exec "$here/shell.sh" ;;
esac

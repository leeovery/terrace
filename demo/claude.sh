#!/usr/bin/env bash
# A Claude Code session in a demo world of its own, for M3's done-when
# (spec 13.4.2): an applied world at /tmp/terrace-claude (DEMO_WORLD moves
# it), set up with terrace setup, and Claude Code opened in its estate with
# the world's environment and the world's home, so none of the user's own
# Claude Code settings, hooks, plugins or MCP servers load, and nothing the
# session runs reaches the real AWS, git or terrace state.
#
# Claude Code signs in with the long-lived token `claude setup-token` makes,
# kept in the login keychain under terrace-demo-claude-token and handed to
# the session as CLAUDE_CODE_OAUTH_TOKEN: the world's home sees no login
# keychain, so a login made inside it would last only until the world is
# built again.
#
# Usage:  demo/claude.sh          open the session, building the world first
#                                 where there's no applied one with terrace
#         demo/claude.sh new      build the world afresh, then open it
#         demo/claude.sh token    once: make the token in the world, and
#                                 keep what's pasted in the keychain
#         demo/claude.sh shell    a clean shell in the session's world
# shellcheck source=demo/env.sh
source "$(dirname -- "$0")/env.sh" || exit 1
demo_clean_shell "$0" "$@"
set -euo pipefail

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
token_item=terrace-demo-claude-token

die() {
	echo "claude.sh: $*" >&2
	exit 1
}

case "${1:-}" in
"" | new | token | shell) action="${1:-open}" ;;
*)
	echo "usage: demo/claude.sh [new | token | shell]" >&2
	exit 2
	;;
esac

# The session's world is its own, apart from the tapes'.
export DEMO_WORLD="${DEMO_WORLD-/tmp/terrace-claude}"
unset DEMO_SKIP_BUILD

# Claude Code's own binary: the native install's, else the first on the
# PATH. A wrapper of the user's own would bring their settings with it.
find_claude() {
	local found
	if [ -x "$HOME/.local/bin/claude" ]; then
		found="$HOME/.local/bin/claude"
	else
		found="$(command -v claude)" || die "no claude on the PATH; install Claude Code"
	fi
	printf '%s\n' "$found"
}

# Builds an applied world where the folder holds no finished applied world
# with terrace, or where asked to, and is the world's physical path.
ensure_world() {
	local world
	world="$(demo_world 2>/dev/null)" || world=""
	if [ "$1" = new ] || [ -z "$world" ] || [ ! -O "$world" ] || ! demo_is_finished_world "$world" ||
		[ "$(sed -n 2p "$world/$demo_marker")" != applied ] || [ ! -x "$world/bin/terrace" ]; then
		"$here/world.sh" applied >&2
		world="$(demo_world)"
	fi
	printf '%s\n' "$world"
}

# Puts claude alone on a folder of the world's, which the session's PATH
# adds, and has Claude Code take the world's estate as onboarded and
# trusted, which a home of its own would ask about at every build.
prepare_claude() {
	local world="$1" bin="$1/home/.claude-bin" config="$1/home/.claude.json" claude
	claude="$(find_claude)"
	mkdir -p -- "$bin"
	ln -sfn -- "$claude" "$bin/claude"
	[ -e "$config" ] || printf '{"hasCompletedOnboarding": true, "projects": {"%s": {"hasTrustDialogAccepted": true}}}\n' \
		"$world/home/infra" >"$config"
}

# What runs claude in the world: its folder on the PATH, colour as Ghostty
# reports it, and no traffic but the model's; given --token first, the
# token read from descriptor 3, then closed.
# shellcheck disable=SC2016 # expanded by the world's shell
launch='export PATH="$PATH:$HOME/.claude-bin" COLORTERM=truecolor CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
if [ "${1:-}" = --token ]; then
	shift
	IFS= read -r CLAUDE_CODE_OAUTH_TOKEN <&3 && exec 3<&-
	export CLAUDE_CODE_OAUTH_TOKEN
fi
exec claude "$@"'

# The token from the keychain, or nothing where there's none.
read_token() {
	security find-generic-password -s "$token_item" -w 2>/dev/null || true
}

# Runs claude setup-token in the world, so it writes nothing of the user's,
# then keeps the token pasted at the prompt. security -i reads its command
# on stdin, so the token is never an argument another process can list.
store_token() {
	local world token
	world="$(ensure_world open)"
	prepare_claude "$world"
	"$world/bin/world-exec" /bin/bash -c "$launch" claude setup-token
	IFS= read -r -s -p "Paste the token it printed: " token
	echo
	case "$token" in
	"" | *[!A-Za-z0-9_-]*) die "that isn't a token: letters, digits, - and _ alone" ;;
	esac
	printf 'add-generic-password -U -a "%s" -s "%s" -w "%s"\n' "$(id -un)" "$token_item" "$token" | security -i ||
		die "couldn't keep the token in the keychain"
	echo "kept in the login keychain as $token_item"
}

# Opens Claude Code in the world's estate, once it's set up. The token
# reaches the session on a descriptor of its own, never as an argument.
open_session() {
	local world token
	token="$(read_token)"
	[ -n "$token" ] || die "no token in the keychain: run demo/claude.sh token once"
	world="$(ensure_world "$1")"
	prepare_claude "$world"
	"$world/bin/world-exec" terrace setup </dev/null || die "terrace setup failed in $world"
	"$world/bin/world-exec" /bin/bash -c "$launch" claude --token 3< <(printf '%s\n' "$token")
}

case "$action" in
open | new) open_session "$action" ;;
token) store_token ;;
shell) exec "$here/shell.sh" ;;
esac

# shellcheck shell=bash
# What world.sh, check.sh, profile.sh and shell.sh share: where the world is,
# and how a folder is known to be one. Bash only: zsh has neither BASH_SOURCE
# nor compgen, and would keep the user's own environment.
[ -n "${BASH_VERSION:-}" ] || {
	echo "demo/env.sh: source it from bash" >&2
	return 1
}

# The tapes' world. A world is named by its physical path, as git names a
# repo's root (macOS keeps /tmp at /private/tmp), so HOME is a prefix of
# every path the tools print.
demo_default_world=/tmp/terrace-demo
# The file that marks a folder as a world: the world's physical path on its
# first line, and on its second the mode it was built in, or "building".
demo_marker=.terrace-demo-world

# The physical path of the folder DEMO_WORLD names, or of the default.
demo_world() {
	CDPATH='' cd -P -- "${DEMO_WORLD:-$demo_default_world}" && pwd
}

# Whether the folder at the physical path $1 holds a world: its marker a
# regular file of the user's own, not a link, naming $1.
demo_is_world() {
	local marker="$1/$demo_marker"
	[ -f "$marker" ] && [ ! -L "$marker" ] && [ -O "$marker" ] && [ "$(head -n 1 -- "$marker")" = "$1" ]
}

# The mode the world at $1 was built in, or "building" for one not finished.
demo_world_mode() {
	sed -n 2p "$1/$demo_marker"
}

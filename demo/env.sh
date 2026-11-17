# shellcheck shell=bash
# What world.sh, check.sh, profile.sh and shell.sh share: where the world is,
# how a folder is known to be one, and how to run in it. Bash only: zsh has
# neither BASH_SOURCE nor compgen, and would keep the user's own environment.
[ -n "${BASH_VERSION:-}" ] || {
	echo "demo/env.sh: source it from bash" >&2
	return 1
}

# The tapes' world. A world is named by its physical path, as git names a
# repo's root, so HOME is a prefix of every path the tools print.
demo_default_world=/tmp/terrace-demo
# The file that marks a folder as a world: the world's physical path on its
# first line, and on its second the mode it was built in, or "building".
demo_marker=.terrace-demo-world
# All a world's folder may hold. A Finder's .DS_Store is let through, since
# opening the folder in Finder writes one.
demo_entries=".terrace-demo-world .DS_Store applied.log bin check env gitconfig home tmp"

# The physical path of the folder DEMO_WORLD names, or of the default where
# it's unset. A DEMO_WORLD set but empty names nothing.
demo_world() {
	[ -n "${DEMO_WORLD-$demo_default_world}" ] || {
		echo "DEMO_WORLD is set but empty" >&2
		return 1
	}
	CDPATH='' cd -P -- "${DEMO_WORLD-$demo_default_world}" && pwd
}

# Whether the folder at the physical path $1 holds a world: its marker a
# regular file of the user's own, not a link, naming $1.
demo_is_world() {
	local marker="$1/$demo_marker"
	[ -f "$marker" ] && [ ! -L "$marker" ] && [ -O "$marker" ] && [ "$(head -n 1 "$marker")" = "$1" ]
}

# Whether the folder at the physical path $1 holds a world that's finished
# building.
demo_is_finished_world() {
	demo_is_world "$1" && [ "$(sed -n 2p "$1/$demo_marker")" != building ]
}

# The names in the folder $1, one a line, read by glob rather than ls, whose
# output a CLICOLOR_FORCE would colour.
demo_list() {
	local entry
	for entry in "$1"/* "$1"/.[!.]* "$1"/..?*; do
		[ -e "$entry" ] || [ -L "$entry" ] || continue
		printf '%s\n' "${entry##*/}"
	done
}

# The first name in the folder $1 that no world makes, if there's one.
demo_foreign_entry() {
	local entry
	while IFS= read -r entry; do
		case " $demo_entries " in
		*" $entry "*) ;;
		*)
			printf '%s\n' "$entry"
			return 0
			;;
		esac
	done < <(demo_list "$1")
	return 1
}

# Turns off the demo's TERRACE_DEMO_* switches in this shell.
demo_switches_off() {
	local name
	for name in $(compgen -e); do
		case "$name" in
		TERRACE_DEMO_*) unset "$name" ;;
		esac
	done
}

# Runs a command in the world at DEMO_WORLD.
demo_in_world() {
	"$DEMO_WORLD/bin/world-exec" "$@"
}

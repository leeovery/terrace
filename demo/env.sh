# shellcheck shell=bash
# What the demo's scripts share: a clean shell to run in, where the world is,
# how a folder is known to be one, and how to run in it. Bash only: zsh has
# neither BASH_SOURCE nor compgen, and would keep the user's own environment.
[ -n "${BASH_VERSION:-}" ] || {
	echo "demo/env.sh: source it from bash" >&2
	return 1
}
[ "$(uname -s)" = Darwin ] || {
	echo "demo/: the demo world runs on macOS only, as terrace does" >&2
	return 1
}

# A shell demo_clean_shell has run again holds no function, since env -i
# leaves none to import: a function here means the run again failed open.
if [ "${DEMO_CLEAN_SHELL:-}" = "$$" ] && [ -n "$(declare -F)" ]; then
	echo "demo/env.sh: the clean shell holds functions it shouldn't" >&2
	return 1
fi

# All a demo script takes of its caller's environment: where things are,
# claude.sh's world, Claude Code and token file among them, the terminal,
# and what the build needs to find its tools and fetch modules:
# PATH, mise's variables and folders, Go's caches, proxy, toolchain and
# config file, and the HTTP proxy. A pattern ending in * takes every name it
# starts. GOFLAGS stays out, so the caller's flags can't change the build.
demo_inputs=(HOME PATH TMPDIR DEMO_WORLD DEMO_SKIP_BUILD TERM TERMINFO TERMINFO_DIRS
	DEMO_CLAUDE DEMO_CLAUDE_WORLD DEMO_CLAUDE_TOKEN_FILE
	'MISE_*' XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME
	GOPATH GOMODCACHE GOCACHE GOPROXY GOTOOLCHAIN GOENV
	HTTPS_PROXY HTTP_PROXY NO_PROXY https_proxy http_proxy no_proxy)

# Runs the script $1 again, with the arguments after it, in the same bash
# holding nothing of its caller's shell but the variables demo_inputs names,
# tracing still if this run traces. Bash takes options (SHELLOPTS,
# BASHOPTS), functions, GLOBIGNORE and BASH_ENV from the environment, any of
# which can turn a guard's listing of a folder into nothing. exec keeps the
# process, so its id marks the shell that's been run again; a mark this run
# didn't make is refused. Written to hold under any options the caller set:
# no process substitution (off in posix mode), no unquoted expansion, no
# empty array (unbound under nounset in bash 3.2), and an exec that returns
# (execfail) ends the script.
demo_clean_shell() {
	local names name pattern vars=() trace=()
	if [ -n "${DEMO_CLEAN_SHELL+set}" ]; then
		[ "$DEMO_CLEAN_SHELL" = "$$" ] || {
			echo "demo/: DEMO_CLEAN_SHELL is set, but not by this run of $1; unset it" >&2
			exit 1
		}
		unset DEMO_CLEAN_SHELL
		return 0
	fi
	case "$-" in
	*x*) trace=(-x) ;;
	esac
	names="$(compgen -e)"
	while IFS= read -r name; do
		for pattern in "${demo_inputs[@]}"; do
			# shellcheck disable=SC2254 # a pattern, as demo_inputs says
			case "$name" in
			$pattern)
				vars+=("$name=${!name}")
				break
				;;
			esac
		done
	done <<<"$names"
	exec /usr/bin/env -i ${vars[@]+"${vars[@]}"} DEMO_CLEAN_SHELL="$$" \
		"$BASH" --noprofile --norc ${trace[@]+"${trace[@]}"} "$@"
	echo "demo/: can't run $1 again in a clean shell" >&2
	exit 1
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

# The names in the folder $1, one a line, as find lists them: never by glob,
# which a caller's options can empty, or by ls, whose output a CLICOLOR_FORCE
# colours. Fails if find can't list the folder, or a name holds a newline,
# which would read as two.
demo_list() {
	local names odd
	names="$(find "$1" -mindepth 1 -maxdepth 1 -print)" || return 1
	odd="$(find "$1" -mindepth 1 -maxdepth 1 -name "*"$'\n'"*" -print)" || return 1
	[ -z "$odd" ] || return 1
	[ -z "$names" ] || printf '%s\n' "$names" | sed 's|.*/||'
}

# The first name in the folder $1 that no world makes, if there's one. A
# folder it can't list holds one, so a guard fails closed.
demo_foreign_entry() {
	local names name
	names="$(demo_list "$1")" || {
		echo "an entry find can't list"
		return 0
	}
	while IFS= read -r name; do
		case " $demo_entries " in
		*" $name "*) ;;
		*)
			printf '%s\n' "$name"
			return 0
			;;
		esac
	done <<<"$names"
	return 1
}

# Whether the folder $1 holds nothing, or nothing but a Finder's .DS_Store,
# a file and not a link. A folder it can't list isn't empty.
demo_is_empty() {
	local names
	names="$(demo_list "$1")" || return 1
	[ -z "$names" ] || { [ "$names" = .DS_Store ] && [ -f "$1/.DS_Store" ] && [ ! -L "$1/.DS_Store" ]; }
}

# Turns off the demo's TERRACE_DEMO_* switches in this shell.
demo_switches_off() {
	local names name
	names="$(compgen -e)"
	while IFS= read -r name; do
		case "$name" in
		TERRACE_DEMO_*) unset "$name" ;;
		esac
	done <<<"$names"
}

# Runs a command in the world at DEMO_WORLD.
demo_in_world() {
	"$DEMO_WORLD/bin/world-exec" "$@"
}

# shellcheck shell=bash
# The world's environment, for world.sh as it builds and for profile.sh: the
# world's home, tools and git, and nothing of the user's own. DEMO_WORLD
# names the world by its physical path before this is sourced.
#
# Whatever the user's shell carries that could change what git, Terragrunt,
# OpenTofu, AWS or terrace do is unset: credentials and profiles, plugin
# caches, a git directory, the demo's own switches.
for name in $(compgen -e); do
	case "$name" in
	AWS_* | GIT_* | TF_* | TG_* | TERRAGRUNT_* | TERRACE_*) unset "$name" ;;
	esac
done
unset name XDG_CONFIG_HOME NO_COLOR FORCE_COLOR

export HOME="$DEMO_WORLD/home"
export PATH="$DEMO_WORLD/bin:$PATH"
export GIT_CONFIG_GLOBAL="$DEMO_WORLD/gitconfig"
export GIT_CONFIG_NOSYSTEM=1
export TG_TF_PATH=tofu
export TZ=UTC

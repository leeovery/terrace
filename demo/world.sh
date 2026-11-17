#!/usr/bin/env bash
# The world terrace's tapes record in and its end-to-end tests run against,
# built under /tmp/terrace-demo (DEMO_WORLD moves it). It reaches nothing
# real: a home of its own, with an estate at ~/infra that runs real, pinned
# Terragrunt and OpenTofu on local state with terraform_data resources, so
# every plan and apply runs offline.
#
#   .terrace-demo-world  the marker: the world's path, and its mode
#   bin/                 terrace, built from this checkout at a pinned
#                        version; the Terragrunt and OpenTofu mise.toml pins;
#                        world-exec, which runs a command in the world
#   env                  the world's environment, one KEY=VALUE a line
#   gitconfig            the world's own git config (GIT_CONFIG_GLOBAL)
#   home/.aws/config     every profile terrace.hcl's tiers name
#   home/infra/          the estate, copied from demo/estate/, as a git repo
#
# Every commit is dated, so every hash is the same on every build.
#
# Usage:  demo/world.sh fresh      the estate with nothing applied
#         demo/world.sh applied    everything applied, then demo/change/
#                                  staged: a replacement, a destroy, a move,
#                                  a removal from state, and two new units,
#                                  one reading the other's outputs
#
# DEMO_SKIP_BUILD=1 builds the world without terrace.
set -euo pipefail
unset CDPATH

# The release the header shows.
version=0.1.0
# All a world's folder may hold. A folder holding anything else is never
# emptied; check.sh keeps what it writes in check/.
entries=".terrace-demo-world applied.log bin check env gitconfig home"

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
root="$(dirname -- "$here")"
# shellcheck source=demo/env.sh
source "$here/env.sh"

die() {
	echo "world.sh: $*" >&2
	exit 1
}

case "${1:-}" in
fresh | applied) mode="$1" ;;
*)
	echo "usage: demo/world.sh fresh | applied" >&2
	exit 2
	;;
esac

# The demo's switches reach nothing the build runs.
for name in $(compgen -e); do
	case "$name" in
	TERRACE_DEMO_*) unset "$name" ;;
	esac
done

# Refuses a folder world.sh mustn't empty, whatever it holds: the root, and
# the user's home, the checkout, or a folder holding either.
guard_path() {
	local home held
	[ "$world" != / ] || die "DEMO_WORLD names /; set it to a folder of its own"
	home="$(cd -P -- "$HOME" && pwd)" || die "can't reach HOME, $HOME"
	for held in "$home" "$root"; do
		case "$held/" in
		"$world"/*) die "$world is or holds $held; set DEMO_WORLD to a folder of its own" ;;
		esac
	done
}

# Refuses a folder holding anything but a world: a marker that isn't the
# world's own, or an entry no world makes.
guard_contents() {
	local listing entry
	listing="$(ls -A -- "$world")" || die "can't list $world"
	[ -n "$listing" ] || return 0
	demo_is_world "$world" ||
		die "$world holds something other than a demo world; set DEMO_WORLD to an empty folder"
	while IFS= read -r entry; do
		case " $entries " in
		*" $entry "*) ;;
		*) die "$world holds $entry, which no world makes; set DEMO_WORLD to a folder of its own" ;;
		esac
	done <<<"$listing"
}

# Terragrunt and OpenTofu at the versions mise.toml pins.
resolve_tools() {
	terragrunt="$(mise -C "$root" which terragrunt)" ||
		die "mise has no Terragrunt at the version mise.toml pins: run 'mise install' in $root"
	tofu="$(mise -C "$root" which tofu)" ||
		die "mise has no OpenTofu at the version mise.toml pins: run 'mise install' in $root"
}

# terrace, built into the lock until the old world is gone.
build_terrace() {
	[ "${DEMO_SKIP_BUILD:-}" != 1 ] || return 0
	[ -d "$root/cmd/terrace" ] ||
		die "no cmd/terrace in $root to build terrace from; DEMO_SKIP_BUILD=1 builds the world without it"
	(cd -- "$root" && go build -tags demo -ldflags "-X main.version=$version" -o "$lock/terrace" ./cmd/terrace) ||
		die "building terrace failed"
}

mark() {
	printf '%s\n%s\n' "$world" "$1" >"$world/$demo_marker"
}

empty_world() {
	local entry
	for entry in $entries; do
		rm -rf -- "${world:?}/$entry"
	done
}

install_bin() {
	mkdir -p "$world/bin"
	ln -s "$terragrunt" "$world/bin/terragrunt"
	ln -s "$tofu" "$world/bin/tofu"
	[ ! -f "$lock/terrace" ] || mv "$lock/terrace" "$world/bin/terrace"
	cp "$here/world-exec" "$world/bin/world-exec"
	chmod +x "$world/bin/world-exec"
}

# The world's whole environment. world-exec adds the caller's terminal,
# locale, user, shell, TMPDIR and TERRACE_DEMO_* switches, and nothing else:
# XDG_STATE_HOME stays unset, so terrace keeps its records under the world's
# HOME.
write_env() {
	cat >"$world/env" <<EOF
DEMO_WORLD=$world
HOME=$world/home
PATH=$world/bin:$PATH
GIT_CONFIG_GLOBAL=$world/gitconfig
GIT_CONFIG_NOSYSTEM=1
TG_TF_PATH=tofu
TZ=UTC
AWS_EC2_METADATA_DISABLED=true
EOF
}

write_gitconfig() {
	cat >"$world/gitconfig" <<'EOF'
[user]
	name = Ada Webb
	email = ada@acme.example
[commit]
	gpgSign = false
[init]
	defaultBranch = main
EOF
}

in_world() {
	"$world/bin/world-exec" "$@"
}

# The files under demo/$1 that the checkout's git doesn't ignore, copied
# into the estate, so state, caches and a Finder's .DS_Store left there
# never reach the world or its commits.
copy_in() {
	(cd -- "$here/$1" && git ls-files -co --exclude-standard -z | tar --null -T - -cf -) |
		tar -C "$world/home/infra" -xf -
}

# A commit dated $1 of the paths after $2, with the message $2.
commit() {
	local date="$1" message="$2"
	shift 2
	in_world git add -- "$@"
	in_world env GIT_AUTHOR_DATE="$date" GIT_COMMITTER_DATE="$date" git commit -qm "$message"
}

# The estate and its history, as demo/estate/ holds it.
build_estate() {
	mkdir -p "$world/home/infra"
	copy_in estate
	in_world git init -q
	commit 2026-09-01T09:00:00Z "Start the estate" .gitignore root.hcl terrace.hcl
	commit 2026-09-02T09:00:00Z "Add acme-shared" acme-shared
	commit 2026-09-03T09:00:00Z "Add acme-prod" acme-prod
	commit 2026-09-04T09:00:00Z "Add acme-staging" acme-staging
}

# A profile for each account and each use a tier names it for: plans,
# applies and the delete sign-in, all through one SSO session. The start URL
# is AWS's documentation placeholder.
write_aws_config() {
	local guard_file account id
	mkdir -p "$world/home/.aws"
	{
		printf '[sso-session acme]\nsso_start_url = https://my-sso-portal.awsapps.com/start\nsso_region = eu-west-1\n'
		for guard_file in "$world"/home/infra/*/account.hcl; do
			account="$(basename -- "$(dirname -- "$guard_file")")"
			id="$(sed -n 's/^ *account_id *= *"\([0-9]*\)".*/\1/p' "$guard_file")"
			[ -n "$id" ] || die "no account_id in $guard_file"
			aws_profile "$account" "$id" ReadOnlyAccess
			aws_profile "$account-apply" "$id" ApplyAccess
			aws_profile "$account-delete" "$id" DeleteAccess
		done
	} >"$world/home/.aws/config"
}

aws_profile() {
	printf '\n[profile %s]\nsso_session = acme\nsso_account_id = %s\nsso_role_name = %s\nregion = eu-west-1\n' "$@"
}

# Everything applied, then the change staged on top. The apply's log stays
# in the world, and is shown only when the apply fails.
apply_and_stage() {
	in_world terragrunt run --all --non-interactive apply >"$world/applied.log" 2>&1 || {
		cat "$world/applied.log" >&2
		die "applying the estate failed"
	}
	copy_in change
	in_world git add -A
}

mkdir -p -- "${DEMO_WORLD:-$demo_default_world}"
world="$(demo_world)" || die "can't reach ${DEMO_WORLD:-$demo_default_world}"
guard_path
lock="$world.lock"
mkdir -- "$lock" 2>/dev/null ||
	die "$world is being built by another world.sh; if none is running, remove $lock"
trap 'rm -rf -- "$lock"' EXIT
guard_contents
resolve_tools
build_terrace
empty_world
mark building
install_bin
write_env
write_gitconfig
build_estate
write_aws_config
[ "$mode" = fresh ] || apply_and_stage
mark "$mode"
echo "world.sh: $mode world at $world"

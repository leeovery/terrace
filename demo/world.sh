#!/usr/bin/env bash
# The world terrace's tapes record in and its end-to-end tests run against,
# built under /tmp/terrace-demo (DEMO_WORLD moves it). It reaches nothing
# real: a home of its own, with an estate at ~/infra that runs real, pinned
# Terragrunt and OpenTofu on local state with terraform_data resources, so
# every plan and apply runs offline.
#
#   bin/            terrace, built from this checkout at a pinned version,
#                   and the Terragrunt and OpenTofu that mise.toml pins
#   gitconfig       the world's own git config (GIT_CONFIG_GLOBAL)
#   home/.aws/      an AWS config with every profile terrace.hcl's tiers name
#   home/infra/     the estate, copied from demo/estate/, as a git repo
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

# The release the header shows.
version=0.1.0
# The file that marks a directory as a world, so a DEMO_WORLD holding
# anything else is never emptied.
marker=.terrace-demo-world

here="$(cd "$(dirname "$0")" && pwd)"
root="$(dirname "$here")"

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

# The world is named by its physical path, as git names a repo's root
# (macOS keeps /tmp at /private/tmp), so HOME is a prefix of every path the
# tools print.
mkdir -p "${DEMO_WORLD:-/tmp/terrace-demo}"
world="$(cd -P "${DEMO_WORLD:-/tmp/terrace-demo}" && pwd)"
[ -z "$(ls -A "$world")" ] || [ -f "$world/$marker" ] ||
	die "$world holds something other than a demo world; set DEMO_WORLD to an empty directory"
rm -rf "$world"
mkdir -p "$world/bin"
touch "$world/$marker"
estate="$world/home/infra"

# Terragrunt and OpenTofu at the versions mise.toml pins.
tools() {
	local tool path
	for tool in terragrunt tofu; do
		path="$(mise -C "$root" which "$tool")" ||
			die "mise has no $tool at the version mise.toml pins: run 'mise install' in $root"
		ln -s "$path" "$world/bin/$tool"
	done
}

# terrace, built with the user's own HOME, where Go keeps its caches.
build_terrace() {
	[ "${DEMO_SKIP_BUILD:-}" = 1 ] && return
	[ -d "$root/cmd/terrace" ] ||
		die "no cmd/terrace in $root to build terrace from; DEMO_SKIP_BUILD=1 builds the world without it"
	(cd "$root" && go build -tags demo -ldflags "-X main.version=$version" -o "$world/bin/terrace" ./cmd/terrace)
}

gitconfig() {
	cat >"$GIT_CONFIG_GLOBAL" <<'EOF'
[user]
	name = Ada Webb
	email = ada@acme.example
[commit]
	gpgSign = false
[init]
	defaultBranch = main
EOF
}

# A profile for each account and each use a tier names it for: plans,
# applies and the delete sign-in, all through one SSO session.
aws_config() {
	local guard account id
	mkdir -p "$HOME/.aws"
	{
		printf '[sso-session acme]\nsso_start_url = https://acme.awsapps.com/start\nsso_region = eu-west-1\n'
		for guard in "$estate"/*/account.hcl; do
			account="$(basename "$(dirname "$guard")")"
			id="$(sed -n 's/^ *account_id *= *"\([0-9]*\)".*/\1/p' "$guard")"
			aws_profile "$account" "$id" ReadOnlyAccess
			aws_profile "$account-apply" "$id" ApplyAccess
			aws_profile "$account-delete" "$id" DeleteAccess
		done
	} >"$HOME/.aws/config"
}

aws_profile() {
	printf '\n[profile %s]\nsso_session = acme\nsso_account_id = %s\nsso_role_name = %s\nregion = eu-west-1\n' "$@"
}

# A commit dated $1 of the paths after $2, with the message $2.
commit() {
	local date="$1" message="$2"
	shift 2
	git add -- "$@"
	GIT_AUTHOR_DATE="$date" GIT_COMMITTER_DATE="$date" git commit -qm "$message"
}

# The files under demo/$1 that the checkout's git doesn't ignore, copied
# into the estate, so state, caches and a Finder's .DS_Store left there
# never reach the world or its commits.
copy_in() {
	(cd "$here/$1" && git ls-files -co --exclude-standard -z | tar --null -T - -cf -) | tar -C "$estate" -xf -
}

# The estate and its history, as demo/estate/ holds it.
build_estate() {
	mkdir -p "$estate"
	copy_in estate
	cd "$estate"
	git init -q
	commit 2026-09-01T09:00:00Z "Start the estate" .gitignore root.hcl terrace.hcl
	commit 2026-09-02T09:00:00Z "Add acme-shared" acme-shared
	commit 2026-09-03T09:00:00Z "Add acme-prod" acme-prod
	commit 2026-09-04T09:00:00Z "Add acme-staging" acme-staging
}

# Everything applied, then the change staged on top. Its log stays in the
# world, and is shown only when an apply fails.
apply_and_stage() {
	terragrunt run --all --non-interactive apply >"$world/applied.log" 2>&1 || {
		cat "$world/applied.log" >&2
		die "applying the estate failed"
	}
	copy_in change
	git add -A
}

tools
build_terrace
export DEMO_WORLD="$world"
# shellcheck source=demo/env.sh
source "$here/env.sh"
gitconfig
build_estate
aws_config
[ "$mode" = fresh ] || apply_and_stage
echo "world.sh: $mode world at $world"

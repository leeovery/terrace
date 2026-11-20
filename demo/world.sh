#!/usr/bin/env bash
# The world terrace's tapes record in and its end-to-end tests run against,
# built under /tmp/terrace-demo (DEMO_WORLD moves it). It reaches nothing
# real: a home of its own, with an estate at ~/infra that runs real, pinned
# Terragrunt and OpenTofu on local state with terraform_data resources, so
# every plan and apply runs offline.
#
#   .terrace-demo-world  the marker: the world's path, and its mode
#   applied.log          the apply an applied world was built with
#   bin/                 terrace, built from this checkout at a pinned
#                        version; the Terragrunt and OpenTofu mise.toml pins;
#                        git; world-exec, which runs a command in the world
#   check/               what check.sh writes
#   env                  the world's environment, one KEY=VALUE a line
#   gitconfig            the world's own git config (GIT_CONFIG_GLOBAL)
#   home/.aws/config     every profile terrace.hcl's tiers name
#   home/infra/          the estate, copied from demo/estate/, as a git repo
#   home/catalog/        the units its stack generates, from demo/catalog/
#   tmp/                 the world's TMPDIR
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
# shellcheck source=demo/env.sh
source "$(dirname -- "$0")/env.sh" || exit 1
demo_clean_shell "$0" "$@"
set -euo pipefail

# The release the header shows.
version=0.1.0

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
root="$(dirname -- "$here")"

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

# The world's folder, by its physical path. A newline in it would split
# every list of paths the build makes, and a colon the world's PATH.
resolve_world() {
	local target="${DEMO_WORLD-$demo_default_world}"
	[ -n "$target" ] || die "DEMO_WORLD is set but empty"
	case "$target" in
	*$'\n'*) die "DEMO_WORLD holds a newline" ;;
	esac
	mkdir -p -- "$target"
	world="$(demo_world)" || die "can't reach $target"
	case "$world" in
	*$'\n'*) die "$world holds a newline" ;;
	*:*) die "$world holds a colon, which would split the world's PATH" ;;
	esac
}

# Refuses a folder world.sh mustn't empty, whatever it holds: one of
# another user's, and the user's home, the checkout, or a folder holding
# either, compared as folders rather than as paths, which a case change or a
# firmlink would get past.
guard_path() {
	local protected folder
	[ -O "$world" ] || die "$world isn't yours; set DEMO_WORLD to a folder of your own"
	for protected in "$HOME" "$root"; do
		folder="$(cd -P -- "$protected" && pwd)" || die "can't reach $protected"
		while :; do
			[ ! "$world" -ef "$folder" ] || die "$world is or holds $protected; set DEMO_WORLD to a folder of its own"
			[ "$folder" != / ] || break
			folder="$(dirname -- "$folder")"
		done
	done
}

# Keeps a second world.sh off this world until this one ends, and ends this
# one on an interrupt, since Terragrunt exits 0 after one.
take_lock() {
	lock="$world.lock"
	if ! mkdir -- "$lock" 2>/dev/null; then
		[ ! -d "$lock" ] || die "another world.sh is building $world; if none is, remove $lock"
		die "can't make $lock beside the world: $(mkdir -- "$lock" 2>&1)"
	fi
	trap 'rm -rf -- "$lock"' EXIT
	# Bash runs the trap as the interrupted command ends, inside its
	# redirection, so the trap writes to the stderr world.sh started with.
	exec 9>&2
	trap 'echo "world.sh: interrupted" >&9; exit 1' INT TERM
}

# Refuses a folder holding anything but a world: a marker that isn't the
# world's own, or an entry no world makes. A folder find can't list holds
# something.
guard_contents() {
	local foreign
	! demo_is_empty "$world" || return 0
	demo_is_world "$world" ||
		die "$world holds something other than a demo world; set DEMO_WORLD to an empty folder"
	if foreign="$(demo_foreign_entry "$world")"; then
		die "$world holds $foreign, which no world makes; set DEMO_WORLD to a folder of its own"
	fi
}

# Fails unless the tool at $1 is the version mise.toml pins for $2, which a
# mise.local.toml or a MISE_*_VERSION could override.
check_pin() {
	local pin version_line
	pin="$(sed -n "s/^$2 *= *\"\(.*\)\"/\1/p" "$root/mise.toml")"
	[ -n "$pin" ] || die "mise.toml pins no $2"
	version_line="$("$1" --version)" || die "$1 --version failed"
	version_line="${version_line%%$'\n'*}"
	case "$version_line" in
	*" v$pin") ;;
	*) die "$1 is '$version_line', not the v$pin mise.toml pins; is a mise.local.toml or MISE_*_VERSION overriding it?" ;;
	esac
}

# Terragrunt and OpenTofu at the versions mise.toml pins, and git's own
# binary, as git names it, rather than a shim that runs it.
resolve_tools() {
	terragrunt="$(mise -C "$root" which terragrunt)" ||
		die "mise has no Terragrunt at the version mise.toml pins: run 'mise install' in $root"
	tofu="$(mise -C "$root" which tofu)" ||
		die "mise has no OpenTofu at the version mise.toml pins: run 'mise install' in $root"
	check_pin "$terragrunt" terragrunt
	check_pin "$tofu" opentofu
	git="$(git --exec-path)/git" || die "no git on PATH"
	[ -x "$git" ] || die "git names $git as itself, which isn't there"
}

# terrace, built into the lock until the old world is gone.
build_terrace() {
	[ "${DEMO_SKIP_BUILD:-}" != 1 ] || return 0
	[ -d "$root/cmd/terrace" ] ||
		die "no cmd/terrace in $root to build terrace from; DEMO_SKIP_BUILD=1 builds the world without it"
	(cd -- "$root" && go build -trimpath -buildvcs=false -tags demo -ldflags "-X main.version=$version" \
		-o "$lock/terrace" ./cmd/terrace) || die "building terrace failed"
}

# Fails unless git and the terrace built, if there's one, run with none of
# the caller's environment, as they will in the world, and terrace reports
# the demo's version: checked before the old world goes.
check_built() {
	local reported
	env -i PATH=/usr/bin:/bin "$git" --version >/dev/null 2>&1 ||
		die "$git doesn't run without the caller's environment"
	[ -e "$lock/terrace" ] || return 0
	reported="$(env -i PATH=/usr/bin:/bin "$lock/terrace" --version)" || die "terrace --version failed"
	case "$reported" in
	*"$version"*) ;;
	*) die "the terrace built reports '$reported', not version $version" ;;
	esac
}

# Writes the marker whole or not at all: through the lock, beside the world.
mark() {
	printf '%s\n%s\n' "$world" "$1" >"$lock/marker"
	mv -f -- "$lock/marker" "$world/$demo_marker"
}

# Deletes the old world's entries, never the folder, with the marker saying
# "building" throughout, so a delete that fails or is cut short leaves a
# world the next build empties. Read-only folders, such as Go's module
# cache makes, are made writable first.
empty_world() {
	local entry
	mark building
	for entry in $demo_entries; do
		[ "$entry" != "$demo_marker" ] || continue
		[ -e "$world/$entry" ] || [ -L "$world/$entry" ] || continue
		[ -L "$world/$entry" ] || chmod -R u+w -- "$world/$entry" 2>/dev/null || true
		rm -rf -- "${world:?}/$entry"
	done
}

install_bin() {
	mkdir -p "$world/bin" "$world/tmp" "$world/home/infra"
	ln -s "$terragrunt" "$world/bin/terragrunt"
	ln -s "$tofu" "$world/bin/tofu"
	ln -s "$git" "$world/bin/git"
	[ ! -f "$lock/terrace" ] || mv "$lock/terrace" "$world/bin/terrace"
	cp "$here/world-exec" "$world/bin/world-exec"
	chmod +x "$world/bin/world-exec"
}

# The world's whole environment, the same whoever builds it and wherever.
# world-exec adds the caller's terminal and TERRACE_DEMO_* switches, and
# nothing else: XDG_STATE_HOME stays unset, so terrace keeps its records
# under the world's HOME.
write_env() {
	cat >"$world/env" <<EOF
DEMO_WORLD=$world
HOME=$world/home
PATH=$world/bin:/usr/bin:/bin:/usr/sbin:/sbin
TMPDIR=$world/tmp
USER=demo
LOGNAME=demo
SHELL=/bin/bash
BASH_SILENCE_DEPRECATION_WARNING=1
LANG=C.UTF-8
LC_ALL=C.UTF-8
TZ=UTC
GIT_CONFIG_GLOBAL=$world/gitconfig
GIT_CONFIG_NOSYSTEM=1
GIT_ATTR_NOSYSTEM=1
TG_TF_PATH=tofu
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

# A git of the checkout's that reads none of the user's config.
in_checkout() {
	env -i PATH="$PATH" HOME="$world/home" GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_ATTR_NOSYSTEM=1 \
		"$git" -C "$root" "$@"
}

# The files under demo/$1 as the checkout's index holds them, copied into
# the world's home folder $2, the estate where it's left out. They take the
# time they're copied as their mtime, since Terragrunt keeps a unit's cache
# while its files' mtimes stand still.
copy_in() {
	local staged="$lock/copy" into="$world/home/${2:-infra}"
	rm -rf -- "$staged"
	mkdir -p "$into"
	in_checkout ls-files -z -- "demo/$1" | in_checkout checkout-index -z --stdin --prefix="$staged/"
	(cd -- "$staged/demo/$1" && tar -cf - .) | tar -C "$into" -xmf -
	rm -rf -- "$staged"
}

# A commit dated $1 of the paths after $2, with the message $2.
commit() {
	local date="$1" message="$2"
	shift 2
	demo_in_world git add -- "$@"
	demo_in_world env GIT_AUTHOR_DATE="$date" GIT_COMMITTER_DATE="$date" git commit -qm "$message"
}

# The estate and its history, as demo/estate/ holds it, in a repo with no
# template, so no hook of the system's runs on its commits; and beside it,
# the catalog its stack's units come from, as demo/catalog/ holds it.
build_estate() {
	copy_in catalog catalog
	copy_in estate
	demo_in_world git init -q --template=
	commit 2026-09-01T09:00:00Z "Start the estate" .gitignore .demo root.hcl terrace.hcl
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

# Fails unless the apply in applied.log ran every unit it didn't exclude,
# each leaving its state: Terragrunt 1.1.6 exits 0 with units failed, as
# after an interrupt.
check_applied() {
	local summary succeeded states
	summary="$(sed -n '/Run Summary/,$p' "$world/applied.log")"
	succeeded="$(sed -n 's/^ *Succeeded *\([0-9]*\)$/\1/p' <<<"$summary")"
	states="$(find "$world/home/infra/.state" -name tofu.tfstate 2>/dev/null | wc -l)"
	if [ -z "$succeeded" ] || grep -qvE '^$|Run Summary|─|^ *(Succeeded|Excluded) +[0-9]+$' <<<"$summary" ||
		[ "$states" -ne "$succeeded" ]; then
		cat "$world/applied.log" >&2
		die "applying the estate left units unapplied: $(tr -s ' \n' ' ' <<<"$summary")"
	fi
}

# Everything applied, then the change staged on top. The apply's log stays
# in the world, and is shown only when the apply fails. The apply's caches
# go before the change comes in, so no unit runs a copy older than the
# change.
apply_and_stage() {
	demo_in_world terragrunt run --all --non-interactive --no-color apply >"$world/applied.log" 2>&1 || {
		cat "$world/applied.log" >&2
		die "applying the estate failed"
	}
	check_applied
	find "$world/home/infra" -type d -name .terragrunt-cache -prune -exec rm -rf {} +
	copy_in change
	demo_in_world git add -A
}

[ ! -f "$HOME/../$demo_marker" ] ||
	die "this shell is inside a demo world (HOME is $HOME); run world.sh from a shell outside it"
resolve_world
DEMO_WORLD="$world"
guard_path
take_lock
guard_contents
resolve_tools
build_terrace
check_built
empty_world
install_bin
write_env
write_gitconfig
build_estate
write_aws_config
[ "$mode" = fresh ] || apply_and_stage
mark "$mode"
echo "world.sh: $mode world at $world"

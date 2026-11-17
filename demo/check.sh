#!/usr/bin/env bash
# Checks that the demo world runs as terrace's tapes and tests need it to,
# with the real, pinned tools and nothing reaching the network:
#
#   fresh          a fresh world's estate plans, its dependents against mock
#                  outputs
#   applied        in an applied world, a plan of acme-prod/production
#                  replaces api/database, destroys an ALB rule, creates
#                  data/stream, and plans data/etl, alone, against mock
#                  outputs; a plan of acme-shared/shared moves, forgets and
#                  excludes; a plan of the estate changes exactly the units
#                  demo/change/ touches; once data/stream applies, data/etl
#                  plans against its real outputs; the staged change applies,
#                  and then the estate plans with no change at all
#   output-change  in acme-prod/production's plan JSON only data/stream's new
#                  output changes; with TERRACE_DEMO_OUTPUT_CHANGE=1,
#                  api/database's endpoint changes too, and api/service's
#                  input changes once api/database applies
#   hold           with TERRACE_DEMO_HOLD naming a file, a plan and an apply
#                  hold until the file goes, then finish; a relative path is
#                  refused
#   slow           TERRACE_DEMO_SLOW=<seconds> makes a plan take that long
#   failure        TERRACE_DEMO_FAIL=1 fails an apply of acme-prod/production
#                  on api/database, so api/service and ops/alarms don't run,
#                  in an applied world and in a fresh one
#   guard          world.sh refuses a world holding a foreign entry, a copy of
#                  a world, HOME and a folder holding it, and a linked marker,
#                  and leaves each as it was
#   env            world-exec, under a poisoned environment, passes the
#                  world's variables, TERM and the switches, and nothing else
#   copy           a copy of a world runs as itself, and leaves the original's
#                  state alone
#   determinism    worlds built at two paths make the commits and stage the
#                  tree whose hashes this file holds
#
# The checks build worlds without terrace, at DEMO_WORLD where it's set, and
# otherwise in folders of their own under /tmp, removed after. They read plan
# JSON with jq.
#
# Usage:  demo/check.sh                every check
#         demo/check.sh fresh failure  the checks named
set -euo pipefail
unset CDPATH

# The applied world's HEAD, and the tree its index stages. A change to
# demo/estate/ or demo/change/ changes them: check them again, here and on
# Linux.
expected_head=14d0c4502a65c9b7ab1518b331aa0eb7c7b4ed60
expected_tree=45a3c601ac52b4add89086a50f47384f598f1718

all_checks="fresh applied output-change hold slow failure guard env copy determinism"

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
# shellcheck source=demo/env.sh
source "$here/env.sh"

fail() {
	echo "check.sh: $*" >&2
	exit 1
}

checks=("$@")
[ ${#checks[@]} -gt 0 ] || read -r -a checks <<<"$all_checks"
for check in "${checks[@]}"; do
	case " $all_checks " in
	*" $check "*) ;;
	*) fail "no check '$check': $all_checks" ;;
	esac
done
command -v jq >/dev/null || fail "jq isn't installed; the checks read plan JSON with it"
demo_switches_off
export DEMO_SKIP_BUILD=1

# The folders the checks made, each removed as check.sh exits.
made=()

is_made() {
	local folder
	for folder in ${made[@]+"${made[@]}"}; do
		[ "$folder" != "$1" ] || return 0
	done
	return 1
}

# Removes a folder the checks made: whole while it holds a world's entries
# alone, its marker naming it, a copy's original among the folders they made,
# or DEMO_WORLD; and otherwise only if it's empty.
remove_made() {
	local named
	named="$([ ! -f "$1/$demo_marker" ] || head -n 1 "$1/$demo_marker")"
	if [ -n "$named" ] && [ ! -L "$1/$demo_marker" ] && ! demo_foreign_entry "$1" >/dev/null &&
		{ is_made "$named" || [ "$named" = "$DEMO_WORLD" ]; }; then
		chmod -R u+w -- "$1" 2>/dev/null || true
		rm -rf -- "$1"
	else
		rmdir -- "$1" 2>/dev/null || echo "check.sh: left $1, which holds more than a world" >&2
	fi
}

remove_all_made() {
	local folder
	for folder in ${made[@]+"${made[@]}"}; do
		remove_made "$folder"
	done
}
trap remove_all_made EXIT

# A new, empty folder under /tmp, by its physical path, in the variable $1:
# short, so a socket under it stays within macOS's 104-byte limit.
new_folder() {
	local folder
	folder="$(mktemp -d /tmp/terrace-demo-check.XXXXXX)" || fail "mktemp failed"
	folder="$(cd -P -- "$folder" && pwd)" || fail "can't reach $folder"
	made+=("$folder")
	printf -v "$1" '%s' "$folder"
}

if [ -z "${DEMO_WORLD+set}" ]; then
	new_folder DEMO_WORLD
fi
DEMO_WORLD="$(demo_world)" || fail "can't reach DEMO_WORLD"
export DEMO_WORLD

# A world at DEMO_WORLD in the mode $1, and the folder for what the checks
# write in it.
world() {
	"$here/world.sh" "$1" >/dev/null || fail "world.sh $1 failed at $DEMO_WORLD"
	work="$DEMO_WORLD/check"
	mkdir -p "$work"
}

# Terragrunt's `run --all` of the OpenTofu command $2 over the folder $1, its
# log on stdout, with any further arguments before the command.
run_all() {
	local folder="$1" command="$2"
	shift 2
	demo_in_world terragrunt run --all --non-interactive --no-color --working-dir "$folder" "$@" "$command" 2>&1
}

# Fails unless the log $2 holds a line matching the extended regex $3; $1
# names the log.
expect() {
	grep -qE -- "$3" <<<"$2" || fail "$1: no line matching: $3"
}

# A plan of the folder $1, its JSON written under the folder $2.
plan_json() {
	local log
	rm -rf -- "$2"
	log="$(run_all "$1" plan --json-out-dir "$2")" || fail "$1's plan failed:"$'\n'"$log"
}

# The units whose plan JSON, under the folder $1, changes anything: a
# resource or output change other than a no-op, or a move. Sorted.
changed_units() {
	local plan
	for plan in $(cd -- "$1" && find . -name tfplan.json); do
		if jq -e '[(.resource_changes // [])[] | select(.change.actions != ["no-op"] or .previous_address != null)]
			+ [(.output_changes // {})[] | select(.actions != ["no-op"])] | length > 0' "$1/$plan" >/dev/null; then
			dirname -- "${plan#./}"
		fi
	done | sort
}

# The outputs that change in the plan JSON under the folder $1, one
# "unit output action" a line, sorted.
changed_outputs() {
	local plan
	for plan in $(cd -- "$1" && find . -name tfplan.json); do
		jq -r --arg unit "$(dirname -- "${plan#./}")" '(.output_changes // {}) | to_entries[]
			| select(.value.actions != ["no-op"]) | "\($unit) \(.key) \(.value.actions | join(","))"' "$1/$plan"
	done | sort
}

check_fresh() {
	local log
	world fresh
	log="$(run_all . plan)" || fail "fresh: the estate's plan failed:"$'\n'"$log"
	expect "fresh plan" "$log" '\[acme-prod/production/api/eu-west-1/service\] .*mock outputs provided'
	expect "fresh plan" "$log" '\[acme-prod/production/api/eu-west-1/database\] tofu: Plan: 2 to add'
}

check_applied() {
	local log mocked report changed staged
	world applied
	log="$(run_all acme-prod/production plan)" || fail "applied: acme-prod/production's plan failed:"$'\n'"$log"
	expect "acme-prod plan" "$log" '\[api/eu-west-1/database\] tofu: +# terraform_data\.main must be replaced'
	expect "acme-prod plan" "$log" '\[api/eu-west-1/alb\] tofu: +# terraform_data\.legacy_redirect will be destroyed'
	expect "acme-prod plan" "$log" '\[data/eu-west-1/stream\] tofu: +# terraform_data\.events will be created'
	expect "acme-prod plan" "$log" '\[web/eu-west-1/cdn\] tofu: No changes\.'
	mocked="$(sed -n 's/.*\[\([^]]*\)\] Config .*mock outputs provided.*/\1/p' <<<"$log" | sort -u)"
	[ "$mocked" = data/eu-west-1/etl ] ||
		fail "applied: acme-prod's units planned against mock outputs aren't data/etl alone:"$'\n'"$mocked"

	report="$work/report.csv"
	log="$(run_all acme-shared/shared plan --report-file "$report" --report-format csv)" ||
		fail "applied: acme-shared/shared's plan failed:"$'\n'"$log"
	expect "acme-shared plan" "$log" '\[iam/eu-west-1/sso\] tofu: +# terraform_data\.readonly has moved to terraform_data\.read_only'
	expect "acme-shared plan" "$log" '\[logs/eu-west-1/archive\] tofu: +# terraform_data\.cloudtrail_2019 will be removed from the OpenTofu state but will not be destroyed'
	expect "acme-shared report" "$(cat "$report")" '^network/eu-west-1/transit,.*,excluded,exclude block'

	plan_json . "$work/plans"
	changed="$(changed_units "$work/plans")"
	staged="$(cd -- "$here/change" && find . -name main.tf -exec dirname {} \; | sed 's|^\./||' | sort)"
	[ "$changed" = "$staged" ] ||
		fail "applied: the estate's plan changes other units than demo/change/ touches:"$'\n'"$changed"

	log="$(run_all acme-prod/production/data/eu-west-1/stream apply)" || fail "applied: data/stream didn't apply:"$'\n'"$log"
	log="$(run_all acme-prod/production/data/eu-west-1/etl plan)" || fail "applied: data/etl's second plan failed:"$'\n'"$log"
	! grep -q 'mock outputs provided' <<<"$log" || fail "applied: data/etl planned against mock outputs once data/stream applied"
	expect "data/etl's second plan" "$log" 'source = "arn:aws:kinesis:eu-west-1:111122223333:stream/acme-prod-events"'

	log="$(run_all . apply)" || fail "applied: the staged change didn't apply:"$'\n'"$log"
	plan_json . "$work/plans"
	changed="$(changed_units "$work/plans")"
	[ -z "$changed" ] || fail "applied: changes left after the staged change applied:"$'\n'"$changed"
}

# Off, the only output that changes is the new data/stream's, so data/etl
# alone waits for round 2; on, api/database's endpoint changes too, so
# api/service and ops/alarms wait with it, and api/service's second plan
# reads the new endpoint.
check_output_change() {
	local changes log stream="data/eu-west-1/stream stream_arn create"
	world applied
	plan_json acme-prod/production "$work/plans"
	changes="$(changed_outputs "$work/plans")"
	[ "$changes" = "$stream" ] ||
		fail "output-change: with the switch off, outputs change:"$'\n'"$changes"
	TERRACE_DEMO_OUTPUT_CHANGE=1 plan_json acme-prod/production "$work/plans"
	changes="$(changed_outputs "$work/plans")"
	[ "$changes" = "api/eu-west-1/database endpoint update"$'\n'"$stream" ] ||
		fail "output-change: with the switch on, outputs change:"$'\n'"$changes"
	log="$(TERRACE_DEMO_OUTPUT_CHANGE=1 run_all acme-prod/production/api/eu-west-1/database apply)" ||
		fail "output-change: api/database didn't apply:"$'\n'"$log"
	log="$(TERRACE_DEMO_OUTPUT_CHANGE=1 run_all acme-prod/production/api/eu-west-1/service plan)" ||
		fail "output-change: api/service's second plan failed:"$'\n'"$log"
	expect "api/service's second plan" "$log" 'database_endpoint = "acme-prod-api\.c9x2k4mzt1qa[^"]*" -> "acme-prod-api-pg16\.c9x2k4mzt1qa'
}

# A run of OpenTofu's command $1 over dns/zones, held until the checks let
# it go, which then finishes printing the line matching $2.
expect_held() {
	local hold="$work/hold" log="$work/hold-$1.log" pid tries=0
	touch "$hold"
	TERRACE_DEMO_HOLD="$hold" run_all acme-shared/shared/dns/eu-west-1/zones "$1" >"$log" &
	pid=$!
	until grep -qF "holding while $hold exists" "$log"; do
		tries=$((tries + 1))
		[ "$tries" -lt 600 ] || {
			rm -f "$hold"
			fail "hold: the $1 never reached the hold:"$'\n'"$(cat "$log")"
		}
		sleep 0.1
	done
	sleep 1
	if ! kill -0 "$pid" 2>/dev/null || grep -qE 'tofu: (Plan:|Apply complete)' "$log"; then
		rm -f "$hold"
		fail "hold: the $1 didn't wait while held:"$'\n'"$(cat "$log")"
	fi
	rm "$hold"
	wait "$pid" || fail "hold: the $1 failed once released:"$'\n'"$(cat "$log")"
	expect "released $1" "$(cat "$log")" "$2"
}

check_hold() {
	local log
	world fresh
	expect_held plan 'tofu: Plan: 1 to add'
	expect_held apply 'tofu: Apply complete! Resources: 1 added'
	if log="$(TERRACE_DEMO_HOLD=relative/hold run_all acme-shared/shared/dns/eu-west-1/zones plan)"; then
		fail "hold: a relative TERRACE_DEMO_HOLD didn't fail the plan"
	fi
	expect "relative hold" "$log" 'TERRACE_DEMO_HOLD names relative/hold, not an absolute path'
}

check_slow() {
	local log started
	world fresh
	started=$SECONDS
	log="$(TERRACE_DEMO_SLOW=3 run_all acme-shared/shared/dns/eu-west-1/zones plan)" || fail "slow: the plan failed:"$'\n'"$log"
	[ $((SECONDS - started)) -ge 3 ] || fail "slow: the plan took under 3 seconds"
}

# Fails unless an apply of acme-prod/production with the failure switch on
# fails on api/database, saying it can't find the engine version $1, and
# runs neither api/service nor ops/alarms, which need it.
expect_failure() {
	local log unit
	if log="$(TERRACE_DEMO_FAIL=1 run_all acme-prod/production apply)"; then
		fail "failure: the apply succeeded with TERRACE_DEMO_FAIL=1"
	fi
	expect "failed apply" "$log" "\[api/eu-west-1/database\] tofu: Error running command 'aws rds create-db-instance "
	expect "failed apply" "$log" "\[api/eu-west-1/database\] tofu: .*Cannot find version $1 for postgres"
	for unit in api/eu-west-1/service ops/eu-west-1/alarms; do
		expect "failed apply" "$log" "Unit '.*/$unit' did not run due to a failure in '.*/api/eu-west-1/database'"
	done
}

check_failure() {
	world applied
	expect_failure 16.1
	world fresh
	expect_failure 15.4
}

# Fails unless world.sh, with the environment's assignments in $2 and
# DEMO_WORLD the folder $3, refuses with a message holding $1.
expect_refused() {
	local why="$1" assignments="$2" folder="$3" out
	# shellcheck disable=SC2086 # the assignments, one word each
	if out="$(env $assignments DEMO_WORLD="$folder" "$here/world.sh" fresh 2>&1)"; then
		fail "guard: world.sh built at $folder, which $why"
	fi
	grep -qF -- "$folder" <<<"$out" || fail "guard: world.sh failed at $folder, which $why, without naming it:"$'\n'"$out"
}

check_guard() {
	local copy home link
	world fresh

	touch "$DEMO_WORLD/foreign"
	expect_refused "holds a foreign entry" "" "$DEMO_WORLD"
	[ -e "$DEMO_WORLD/foreign" ] || fail "guard: the refused world lost its foreign entry"
	rm "$DEMO_WORLD/foreign"

	new_folder copy
	cp -R "$DEMO_WORLD/." "$copy"
	expect_refused "is a copy of a world" "" "$copy"
	[ -d "$copy/home/infra" ] || fail "guard: the refused copy lost its estate"

	new_folder home
	mkdir "$home/user"
	expect_refused "is HOME" "HOME=$home/user" "$home/user"
	expect_refused "holds HOME" "HOME=$home/user" "$home"
	[ -d "$home/user" ] || fail "guard: the refused HOME is gone"
	rmdir "$home/user"

	new_folder link
	ln -s "$DEMO_WORLD/$demo_marker" "$link/$demo_marker"
	expect_refused "has a linked marker" "" "$link"
	[ -L "$link/$demo_marker" ] || fail "guard: the refused folder lost its linked marker"
	rm "$link/$demo_marker"
}

check_env() {
	local names
	world fresh
	names="$(env OTEL_EXPORTER_OTLP_ENDPOINT=http://collector XDG_STATE_HOME=/state TOFU_X=1 OPENTOFU_X=1 \
		CLICOLOR_FORCE=1 TRACEPARENT=00 TF_PLUGIN_CACHE_DIR=/cache TG_PROVIDER_CACHE=1 AWS_PROFILE=admin \
		AWS_ACCESS_KEY_ID=AKIA LANG=C LC_ALL=C USER=someone NO_COLOR=1 TERM=xterm-256color \
		TERRACE_DEMO_FAIL=1 "$DEMO_WORLD/bin/world-exec" env | cut -d= -f1 | sort | tr '\n' ' ')"
	[ "$names" = "AWS_EC2_METADATA_DISABLED DEMO_WORLD GIT_CONFIG_GLOBAL GIT_CONFIG_NOSYSTEM HOME LANG LC_ALL LOGNAME PATH SHELL TERM TERRACE_DEMO_FAIL TG_TF_PATH TMPDIR TZ USER " ] ||
		fail "env: world-exec passed: $names"
	# shellcheck disable=SC2016 # expanded by the world's shell
	[ "$(USER=someone LC_ALL=C demo_in_world sh -c 'printf "%s\n" "$USER" "$LC_ALL" "$TMPDIR" "$PATH"')" = \
		"demo"$'\n'"C.UTF-8"$'\n'"$DEMO_WORLD/tmp"$'\n'"$DEMO_WORLD/bin:/usr/bin:/bin:/usr/sbin:/sbin" ] ||
		fail "env: world-exec's USER, LC_ALL, TMPDIR or PATH isn't the world's"
}

check_copy() {
	local copy state before log
	world applied
	new_folder copy
	cp -R "$DEMO_WORLD/." "$copy"
	[ "$("$copy/bin/world-exec" printenv HOME)" = "$copy/home" ] || fail "copy: the copy's HOME isn't its own"
	state=home/infra/.state/acme-prod/production/api/eu-west-1/database/tofu.tfstate
	before="$(cksum <"$DEMO_WORLD/$state")"
	log="$("$copy/bin/world-exec" terragrunt run --all --non-interactive --no-color \
		--working-dir acme-prod/production/api/eu-west-1/database apply 2>&1)" || fail "copy: the copy's apply failed:"$'\n'"$log"
	[ "$(cksum <"$copy/$state")" != "$before" ] || fail "copy: the copy's apply left its own state as it was"
	[ "$(cksum <"$DEMO_WORLD/$state")" = "$before" ] || fail "copy: the copy's apply changed the original's state"
}

# The world's HEAD and the tree its index stages.
hashes() {
	demo_in_world git rev-parse HEAD && demo_in_world git write-tree
}

# The second world is built at another path, so a path of the world's own
# written into the estate would show.
check_determinism() {
	local expected="$expected_head"$'\n'"$expected_tree" got other
	world applied
	got="$(hashes)" || fail "determinism: can't read the world's hashes"
	[ "$got" = "$expected" ] || fail "determinism: the world's hashes are"$'\n'"$got"$'\n'"not"$'\n'"$expected"
	new_folder other
	got="$(DEMO_WORLD="$other" && world applied && hashes)" || fail "determinism: building a world at $other failed"
	[ "$got" = "$expected" ] || fail "determinism: a world at another path has the hashes"$'\n'"$got"
}

for check in "${checks[@]}"; do
	case "$check" in
	output-change) check_output_change ;;
	*) "check_$check" ;;
	esac
	echo "check.sh: $check ok"
done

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
#                  api/database's endpoint changes too
#   hold           with TERRACE_DEMO_HOLD naming a file, a plan holds until
#                  the file goes, then finishes
#   failure        TERRACE_DEMO_FAIL=1 fails an apply of acme-prod/production
#                  on api/database, so api/service and ops/alarms don't run,
#                  in an applied world and in a fresh one
#   determinism    worlds built at two paths make the commits and stage the
#                  tree whose hashes this file holds
#
# The checks build their worlds in a temporary folder of their own, removed
# after, or at DEMO_WORLD where it's set; never without terrace. They read
# plan JSON with jq.
#
# Usage:  demo/check.sh                every check
#         demo/check.sh fresh failure  the checks named
set -euo pipefail
unset CDPATH

# The applied world's HEAD, and the tree its index stages. A change to
# demo/estate/ or demo/change/ changes them: check them again, here and on
# Linux.
expected_head=50257967f89205feedf0a048e38c28833ff0b9c2
expected_tree=381d18794a929c51fe482af058226186f55890c8

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"
# shellcheck source=demo/env.sh
source "$here/env.sh"

fail() {
	echo "check.sh: $*" >&2
	exit 1
}

command -v jq >/dev/null || fail "jq isn't installed; the checks read plan JSON with it"
for name in $(compgen -e); do
	case "$name" in
	TERRACE_DEMO_*) unset "$name" ;;
	esac
done

# Removes a folder the checks made: whole where world.sh made it a world,
# and otherwise only if it's empty.
remove_world() {
	if demo_is_world "$1"; then
		rm -rf -- "$1"
	else
		rmdir -- "$1" 2>/dev/null || true
	fi
}

if [ -z "${DEMO_WORLD:-}" ]; then
	DEMO_WORLD="$(mktemp -d "${TMPDIR:-/tmp}/terrace-demo-check.XXXXXX")"
	trap 'remove_world "$DEMO_WORLD"' EXIT
fi
mkdir -p -- "$DEMO_WORLD"
DEMO_WORLD="$(demo_world)"
export DEMO_WORLD DEMO_SKIP_BUILD=1
# What the checks write, inside the world, where world.sh allows it.
work="$DEMO_WORLD/check"

checks=(fresh applied output-change hold failure determinism)
[ $# -eq 0 ] || checks=("$@")

world() {
	"$here/world.sh" "$1" >/dev/null
	mkdir -p "$work"
}

# The command given, in the world's estate and environment, with the demo's
# switches as the caller sets them.
in_world() {
	"$DEMO_WORLD/bin/world-exec" "$@"
}

# Terragrunt's `run --all` of the OpenTofu command $2 over the folder $1, its
# log on stdout, with any further arguments before the command.
run_all() {
	local folder="$1" command="$2"
	shift 2
	in_world terragrunt run --all --non-interactive --no-color --working-dir "$folder" "$@" "$command" 2>&1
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
# api/service and ops/alarms wait with it.
check_output_change() {
	local changes stream="data/eu-west-1/stream stream_arn create"
	world applied
	plan_json acme-prod/production "$work/plans"
	changes="$(changed_outputs "$work/plans")"
	[ "$changes" = "$stream" ] ||
		fail "output-change: with the switch off, outputs change:"$'\n'"$changes"
	TERRACE_DEMO_OUTPUT_CHANGE=1 plan_json acme-prod/production "$work/plans"
	changes="$(changed_outputs "$work/plans")"
	[ "$changes" = "api/eu-west-1/database endpoint update"$'\n'"$stream" ] ||
		fail "output-change: with the switch on, outputs change:"$'\n'"$changes"
}

check_hold() {
	local hold="$work/hold" log="$work/hold.log" pid tries=0
	world fresh
	touch "$hold"
	TERRACE_DEMO_HOLD="$hold" run_all acme-shared/shared/dns/eu-west-1/zones plan >"$log" &
	pid=$!
	until grep -q "holding while $hold exists" "$log"; do
		tries=$((tries + 1))
		[ "$tries" -lt 600 ] || {
			rm -f "$hold"
			fail "hold: the plan never reached the hold:"$'\n'"$(cat "$log")"
		}
		sleep 0.1
	done
	sleep 1
	if ! kill -0 "$pid" 2>/dev/null || grep -q 'tofu: Plan:' "$log"; then
		rm -f "$hold"
		fail "hold: the plan didn't wait while held:"$'\n'"$(cat "$log")"
	fi
	rm "$hold"
	wait "$pid" || fail "hold: the plan failed once released:"$'\n'"$(cat "$log")"
	expect "released plan" "$(cat "$log")" 'tofu: Plan: 1 to add'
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

# The world's HEAD and the tree its index stages.
hashes() {
	in_world git rev-parse HEAD
	in_world git write-tree
}

# The second world is built at another path, so a path of the world's own
# written into the estate would show.
check_determinism() {
	local expected="$expected_head"$'\n'"$expected_tree" here_hashes other other_hashes
	world applied
	here_hashes="$(hashes)" || fail "determinism: can't read the world's hashes"
	[ "$here_hashes" = "$expected" ] ||
		fail "determinism: the world's hashes are"$'\n'"$here_hashes"$'\n'"not"$'\n'"$expected"
	other="$(DEMO_WORLD="$(mktemp -d "${TMPDIR:-/tmp}/terrace-demo-check.XXXXXX")" demo_world)"
	other_hashes="$(
		set -e
		DEMO_WORLD="$other"
		work="$other/check"
		world applied
		hashes
	)" || {
		remove_world "$other"
		fail "determinism: building a second world failed"
	}
	remove_world "$other"
	[ "$other_hashes" = "$expected" ] ||
		fail "determinism: a world at another path has the hashes"$'\n'"$other_hashes"
}

for check in "${checks[@]}"; do
	case "$check" in
	fresh | applied | hold | failure | determinism) "check_$check" ;;
	output-change) check_output_change ;;
	*) fail "no check '$check': fresh, applied, output-change, hold, failure or determinism" ;;
	esac
	echo "check.sh: $check ok"
done

#!/usr/bin/env bash
# Checks that the demo world runs as terrace's tapes and tests need it to,
# with the real, pinned tools and nothing reaching the network:
#
#   fresh        a fresh world's estate plans, its dependents against mock
#                outputs
#   applied        in an applied world, a plan of acme-prod/production
#                  replaces api/database, destroys an ALB rule, and plans the
#                  new data/etl against the new data/stream's mock outputs; a
#                  plan of acme-shared/shared moves, forgets and excludes;
#                  once data/stream applies, data/etl plans against its real
#                  outputs; the staged change applies, and then plans with no
#                  changes
#   output-change  api/database's plan, replacing it, changes its endpoint
#                  output with TERRACE_DEMO_OUTPUT_CHANGE=1, and no output
#                  without it
#   failure        TERRACE_DEMO_FAIL=1 fails an apply of acme-prod/production,
#                  in an applied world and in a fresh one
#   determinism    two builds make the same commits and stage the same tree
#
# Each builds the worlds it needs, without terrace. It reads plan JSON with
# jq.
#
# Usage:  demo/check.sh                every check
#         demo/check.sh fresh failure  the checks named
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
mkdir -p "${DEMO_WORLD:-/tmp/terrace-demo}"
DEMO_WORLD="$(cd -P "${DEMO_WORLD:-/tmp/terrace-demo}" && pwd)"
export DEMO_WORLD DEMO_SKIP_BUILD=1
unset TERRACE_DEMO_FAIL TERRACE_DEMO_OUTPUT_CHANGE
checks=(fresh applied output-change failure determinism)
[ $# -eq 0 ] || checks=("$@")

fail() {
	echo "check.sh: $*" >&2
	exit 1
}

world() {
	"$here/world.sh" "$1" >/dev/null
}

# The command given, in the world's estate and environment, with the demo's
# switches on where the caller turns them on.
in_world() {
	(
		fail="${TERRACE_DEMO_FAIL:-}"
		output_change="${TERRACE_DEMO_OUTPUT_CHANGE:-}"
		# shellcheck source=demo/env.sh
		source "$here/env.sh"
		[ -z "$fail" ] || export TERRACE_DEMO_FAIL="$fail"
		[ -z "$output_change" ] || export TERRACE_DEMO_OUTPUT_CHANGE="$output_change"
		cd ~/infra
		"$@"
	)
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

check_fresh() {
	local log
	world fresh
	log="$(run_all . plan)" || fail "fresh: the estate's plan failed:"$'\n'"$log"
	expect "fresh plan" "$log" '\[acme-prod/production/api/eu-west-1/service\] .*mock outputs provided'
	expect "fresh plan" "$log" '\[acme-prod/production/api/eu-west-1/database\] tofu: Plan: 2 to add'
}

check_applied() {
	local log report
	world applied
	log="$(run_all acme-prod/production plan)" || fail "applied: acme-prod/production's plan failed:"$'\n'"$log"
	expect "acme-prod plan" "$log" '\[api/eu-west-1/database\] tofu: +# terraform_data\.main must be replaced'
	expect "acme-prod plan" "$log" '\[api/eu-west-1/alb\] tofu: +# terraform_data\.legacy_redirect will be destroyed'
	expect "acme-prod plan" "$log" '\[data/eu-west-1/stream\] tofu: +# terraform_data\.events will be created'
	expect "acme-prod plan" "$log" '\[data/eu-west-1/etl\] Config .*/data/eu-west-1/stream/.* mock outputs provided'
	expect "acme-prod plan" "$log" '\[web/eu-west-1/cdn\] tofu: No changes\.'

	report="$DEMO_WORLD/report.csv"
	log="$(run_all acme-shared/shared plan --report-file "$report" --report-format csv)" || fail "applied: acme-shared/shared's plan failed:"$'\n'"$log"
	expect "acme-shared plan" "$log" '\[iam/eu-west-1/sso\] tofu: +# terraform_data\.readonly has moved to terraform_data\.read_only'
	expect "acme-shared plan" "$log" '\[logs/eu-west-1/archive\] tofu: +# terraform_data\.cloudtrail_2019 will be removed from the OpenTofu state but will not be destroyed'
	expect "acme-shared report" "$(cat "$report")" '^network/eu-west-1/transit,.*,excluded,exclude block'

	log="$(run_all acme-prod/production/data/eu-west-1/stream apply)" || fail "applied: data/stream didn't apply:"$'\n'"$log"
	log="$(run_all acme-prod/production/data/eu-west-1/etl plan)" || fail "applied: data/etl's second plan failed:"$'\n'"$log"
	! grep -q 'mock outputs provided' <<<"$log" || fail "applied: data/etl planned against mock outputs once data/stream applied"
	expect "data/etl's second plan" "$log" 'source = "arn:aws:kinesis:eu-west-1:111122223333:stream/acme-prod-events"'

	log="$(run_all . apply)" || fail "applied: the staged change didn't apply:"$'\n'"$log"
	log="$(run_all . plan)" || fail "applied: the plan after the apply failed:"$'\n'"$log"
	! grep -qE 'tofu: Plan: ' <<<"$log" || fail "applied: changes left after the staged change applied:"$'\n'"$log"
}

# The outputs that change in acme-prod/production's plan JSON, one
# "unit output action" a line, sorted.
output_changes() {
	local plans="$DEMO_WORLD/plans" log plan
	rm -rf "$plans"
	log="$(run_all acme-prod/production plan --json-out-dir "$plans")" ||
		fail "output-change: acme-prod/production's plan failed:"$'\n'"$log"
	for plan in $(cd "$plans" && find . -name tfplan.json); do
		jq -r --arg unit "$(dirname "${plan#./}")" '(.output_changes // {}) | to_entries[]
			| select(.value.actions != ["no-op"]) | "\($unit) \(.key) \(.value.actions | join(","))"' "$plans/$plan"
	done | sort
}

# Off, the only output that changes is the new data/stream's, so data/etl
# alone waits for round 2; on, api/database's endpoint changes too, so
# api/service and ops/alarms wait with it.
check_output_change() {
	local changes stream="data/eu-west-1/stream stream_arn create"
	world applied
	changes="$(output_changes)"
	[ "$changes" = "$stream" ] ||
		fail "output-change: with the switch off, outputs change:"$'\n'"$changes"
	changes="$(TERRACE_DEMO_OUTPUT_CHANGE=1 output_changes)"
	[ "$changes" = "api/eu-west-1/database endpoint update"$'\n'"$stream" ] ||
		fail "output-change: with the switch on, outputs change:"$'\n'"$changes"
}

# Fails unless an apply of acme-prod/production with the failure switch on
# fails on api/database, saying it can't find the engine version $1.
expect_failure() {
	local log
	if log="$(TERRACE_DEMO_FAIL=1 run_all acme-prod/production apply)"; then
		fail "failure: the apply succeeded with TERRACE_DEMO_FAIL=1"
	fi
	expect "failed apply" "$log" "\[api/eu-west-1/database\] tofu: .*Cannot find version $1 for postgres"
}

check_failure() {
	world applied
	expect_failure 16.1
	world fresh
	expect_failure 15.4
}

# The world's HEAD and the tree its index holds.
hashes() {
	in_world git rev-parse HEAD
	in_world git write-tree
}

# The second world is built elsewhere, so a path of the world's own written
# into the estate would show.
check_determinism() {
	local first second
	world applied
	first="$(hashes)"
	second="$(
		DEMO_WORLD="$DEMO_WORLD.again"
		trap 'rm -rf "$DEMO_WORLD"' EXIT
		world applied
		hashes
	)"
	[ "$first" = "$second" ] || fail "determinism: two builds differ:"$'\n'"$first"$'\n'"$second"
}

for check in "${checks[@]}"; do
	case "$check" in
	fresh | applied | failure | determinism) "check_$check" ;;
	output-change) check_output_change ;;
	*) fail "no check '$check': fresh, applied, output-change, failure or determinism" ;;
	esac
	echo "check.sh: $check ok"
done

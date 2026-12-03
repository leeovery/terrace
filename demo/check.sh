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
#   cancel         a held apply, interrupted through its process group, ends
#                  within seconds with its unit failed
#   slow           TERRACE_DEMO_SLOW=<seconds> makes a plan take that long
#   failure        TERRACE_DEMO_FAIL=1 fails an apply of acme-prod/production
#                  on api/database, so api/service and ops/alarms don't run,
#                  in an applied world and in a fresh one
#   guard          world.sh refuses a world holding a foreign entry, a copy of
#                  a world, HOME and a world holding it, a linked marker, a
#                  .DS_Store that's a folder, and a folder that isn't a world
#                  under a caller's shell options and functions, and leaves
#                  each as it was; it builds in a folder holding only a
#                  .DS_Store file
#   env            world-exec, under a poisoned environment, passes the
#                  world's variables, the terminal and the switches, and
#                  nothing else, and runs in the estate under a caller's
#                  exported cd
#   copy           a copy of a world runs as itself, under a caller's
#                  exported sed too, and leaves the original's state alone
#   claude         claude.sh opens a stand-in Claude Code in a world of its
#                  own, passing it no token and asking the keychain nothing,
#                  and a login bash's, zsh's and sh's PATH names the world's
#                  tools first; it stops before Claude Code starts where
#                  world.sh refuses or fails
#   determinism    worlds built at two paths make the commits and stage the
#                  tree whose hashes this file holds
#   lint           shellcheck passes the scripts, and OpenTofu and Terragrunt
#                  find the estate, the change and the catalog formatted
#
# The checks build worlds without terrace, at DEMO_WORLD where it's set, and
# otherwise in folders of their own under /tmp, removed after. They read plan
# JSON with jq.
#
# Usage:  demo/check.sh                every check
#         demo/check.sh fresh failure  the checks named
# shellcheck source=demo/env.sh
source "$(dirname -- "$0")/env.sh" || exit 1
demo_clean_shell "$0" "$@"
set -euo pipefail

# The applied world's HEAD, and the tree its index stages. A change to
# demo/estate/ or demo/change/ changes them: check them again.
expected_head=d100b7040c12fc6e3c0faad883774b5b28336be5
expected_tree=68f1f91e51e88cfdfb5a1b793b521e814416f279

all_checks="fresh applied output-change hold cancel slow failure guard env copy claude determinism lint"

here="$(cd -P -- "$(dirname -- "$0")" && pwd)"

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
# The held run's process group, and the file that holds it, while one runs.
held="" held_file=""

# Lets the held run go and ends it, if one is running: started in a process
# group of its own, it hears no interrupt check.sh does.
stop_held() {
	[ -n "$held" ] || return 0
	rm -f -- "$held_file"
	kill -INT -- "-$held" 2>/dev/null || true
	wait "$held" 2>/dev/null || true
	held="" held_file=""
}

# The home the claude check runs claude.sh in: emptied as check.sh exits,
# however the check ends, so its folder can go.
claude_home=""

empty_claude_home() {
	[ -n "$claude_home" ] || return 0
	find "$claude_home" -mindepth 1 -delete
	claude_home=""
}

on_exit() {
	stop_held
	empty_claude_home
	remove_all_made
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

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
	staged="$(cd -- "$here/change" && find . \( -name main.tf -o -name terragrunt.hcl \) -exec dirname {} \; |
		sed 's|^\./||' | sort -u)"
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

# Starts a run of OpenTofu's command $1 over dns/zones, held, its log in the
# file $3, in a process group of its own, as a terminal runs a command.
# Returns once the run is held, or fails the check $2.
start_held() {
	local tries=0
	held_file="$work/hold"
	touch "$held_file"
	# Bash can report losing the race to set the run's process group, which
	# the run won by setting its own: that report is all that's dropped.
	{
		set -m
		TERRACE_DEMO_HOLD="$held_file" run_all acme-shared/shared/dns/eu-west-1/zones "$1" >"$3" &
		held=$!
		set +m
	} 2>/dev/null
	until grep -qF "holding while $held_file exists" "$3"; do
		tries=$((tries + 1))
		[ "$tries" -lt 600 ] || fail "$2: the $1 never reached the hold:"$'\n'"$(cat "$3")"
		sleep 0.1
	done
}

# Waits for the held run to end, returning its status.
wait_held() {
	local status=0
	wait "$held" || status=$?
	held="" held_file=""
	return "$status"
}

# A run of OpenTofu's command $1 over dns/zones, held until the checks let
# it go, which then finishes printing the line matching $2.
expect_held() {
	local log="$work/hold-$1.log"
	start_held "$1" hold "$log"
	sleep 1
	if ! kill -0 "$held" 2>/dev/null || grep -qE 'tofu: (Plan:|Apply complete)' "$log"; then
		fail "hold: the $1 didn't wait while held:"$'\n'"$(cat "$log")"
	fi
	rm "$held_file"
	wait_held || fail "hold: the $1 failed once released:"$'\n'"$(cat "$log")"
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

# A held apply cancelled as a terminal cancels it, with an interrupt to its
# process group, ends within seconds with its unit failed, though Terragrunt
# exits 0. The hold's exit code 1 is its trap's: without the trap, it ends
# killed, with -1.
check_cancel() {
	local log started
	world fresh
	log="$work/cancel.log"
	start_held apply cancel "$log"
	started=$SECONDS
	kill -INT -- "-$held"
	wait_held || true
	[ $((SECONDS - started)) -le 5 ] || fail "cancel: the cancelled apply took over 5 seconds to end"
	expect "cancelled apply" "$(cat "$log")" 'Hook "demo_hold" .*exited with non-zero exit code 1:'
	expect "cancelled apply" "$(cat "$log")" '^ *Failed +1$'
}

check_slow() {
	local log started
	world fresh
	started=$SECONDS
	log="$(TERRACE_DEMO_SLOW=3 run_all acme-shared/shared/dns/eu-west-1/zones plan)" || fail "slow: the plan failed:"$'\n'"$log"
	[ $((SECONDS - started)) -ge 3 ] || fail "slow: the plan took under 3 seconds"
	expect "slow plan" "$log" 'Executing hook: demo_slow'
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

# Every path in the folder $1, each link's target, and each file's
# checksum, so a check sees anything a refused build changed.
fingerprint() {
	(
		cd -- "$1" || exit 1
		command find . -print | LC_ALL=C sort
		command find . -type l -exec sh -c 'for link; do printf "%s -> %s\n" "$link" "$(readlink "$link")"; done' sh {} + |
			LC_ALL=C sort
		command find . -type f -exec cksum {} + | LC_ALL=C sort
	)
}

# Fails unless world.sh, with DEMO_WORLD the folder $2 and the environment's
# assignments after it, refuses, saying $1, and leaves the folder as it was.
# It runs in this bash, so a function this bash exports reaches it.
expect_refused() {
	local reason="$1" folder="$2" before out
	shift 2
	before="$(fingerprint "$folder")"
	if out="$(env "$@" DEMO_WORLD="$folder" "$BASH" "$here/world.sh" fresh 2>&1)"; then
		fail "guard: world.sh built at $folder, where it should have said: $reason"
	fi
	grep -qF -- "$reason" <<<"$out" || fail "guard: world.sh refused $folder without saying '$reason':"$'\n'"$out"
	[ "$(fingerprint "$folder")" = "$before" ] || fail "guard: world.sh changed $folder, which it refused"
}

check_guard() {
	local copy decoy home link outside target before finder
	world fresh

	touch "$DEMO_WORLD/foreign"
	expect_refused "holds foreign, which no world makes" "$DEMO_WORLD"
	rm "$DEMO_WORLD/foreign"

	new_folder copy
	cp -R "$DEMO_WORLD/." "$copy"
	expect_refused "holds something other than a demo world" "$copy"

	# With HOME in a world, or HOME the world, guard_path alone refuses: the
	# world holds nothing else, and an empty folder nothing at all.
	mkdir "$DEMO_WORLD/home/user"
	expect_refused "is or holds $DEMO_WORLD/home/user" "$DEMO_WORLD" HOME="$DEMO_WORLD/home/user"
	rmdir "$DEMO_WORLD/home/user"
	new_folder home
	expect_refused "is or holds $home" "$home" HOME="$home"

	# A marker linked to a file that names the folder: world.sh must neither
	# take it as a world's nor write through it.
	new_folder link
	new_folder outside
	target="$outside/marker"
	printf '%s\nfresh\n' "$link" >"$target"
	ln -s "$target" "$link/$demo_marker"
	before="$(cksum <"$target")"
	expect_refused "holds something other than a demo world" "$link"
	[ "$(cksum <"$target")" = "$before" ] || fail "guard: world.sh wrote through a linked marker"
	rm "$link/$demo_marker" "$target"

	# A folder that isn't a world, whatever the caller's shell sets: bash
	# takes options and functions from the environment, either of which
	# could empty the guard's listing.
	new_folder decoy
	mkdir "$decoy/bin" "$decoy/home"
	echo tool >"$decoy/bin/mytool"
	echo notes >"$decoy/home/notes"
	expect_refused "holds something other than a demo world" "$decoy" SHELLOPTS=noglob
	expect_refused "holds something other than a demo world" "$decoy" BASHOPTS=failglob
	(
		# shellcheck disable=SC2329 # exported, for world.sh's bash to take
		find() { :; }
		export -f find
		expect_refused "holds something other than a demo world" "$decoy"
	)
	rm -r "${decoy:?}/bin" "${decoy:?}/home"

	# A folder holding only Finder's .DS_Store counts as empty, while it's a
	# file.
	new_folder finder
	mkdir "$finder/.DS_Store"
	expect_refused "holds something other than a demo world" "$finder"
	rmdir "$finder/.DS_Store"
	touch "$finder/.DS_Store"
	DEMO_WORLD="$finder" "$here/world.sh" fresh >/dev/null || fail "guard: world.sh refused a folder holding only .DS_Store"
}

check_env() {
	local names
	world fresh
	names="$(env OTEL_EXPORTER_OTLP_ENDPOINT=http://collector XDG_STATE_HOME=/state TOFU_X=1 OPENTOFU_X=1 \
		CLICOLOR_FORCE=1 TRACEPARENT=00 TF_PLUGIN_CACHE_DIR=/cache TG_PROVIDER_CACHE=1 AWS_PROFILE=admin \
		AWS_ACCESS_KEY_ID=AKIA LANG=C LC_ALL=C USER=someone NO_COLOR=1 SHELLOPTS=noglob BASH_ENV=/dev/null \
		TERM=xterm-256color TERMINFO=/terminfo TERMINFO_DIRS=/terminfo-dirs TERRACE_DEMO_FAIL=1 \
		"$DEMO_WORLD/bin/world-exec" env | cut -d= -f1 | sort | tr '\n' ' ')"
	[ "$names" = "AWS_EC2_METADATA_DISABLED BASH_SILENCE_DEPRECATION_WARNING DEMO_WORLD GIT_ATTR_NOSYSTEM GIT_CONFIG_GLOBAL GIT_CONFIG_NOSYSTEM HOME LANG LC_ALL LOGNAME PATH SHELL TERM TERMINFO TERMINFO_DIRS TERRACE_DEMO_FAIL TG_TF_PATH TMPDIR TZ USER " ] ||
		fail "env: world-exec passed: $names"
	# shellcheck disable=SC2016 # expanded by the world's shell
	[ "$(USER=someone LC_ALL=C demo_in_world sh -c 'printf "%s\n" "$USER" "$LC_ALL" "$TMPDIR" "$PATH"')" = \
		"demo"$'\n'"C.UTF-8"$'\n'"$DEMO_WORLD/tmp"$'\n'"$DEMO_WORLD/bin:/usr/bin:/bin:/usr/sbin:/sbin" ] ||
		fail "env: world-exec's USER, LC_ALL, TMPDIR or PATH isn't the world's"
	(
		# shellcheck disable=SC2329 # exported, for world-exec's bash to take
		cd() { builtin cd /tmp; }
		export -f cd
		[ "$("$DEMO_WORLD/bin/world-exec" pwd)" = "$DEMO_WORLD/home/infra" ] ||
			fail "env: under an exported cd, world-exec doesn't run in the estate"
	)
}

check_copy() {
	local copy state before log
	world applied
	new_folder copy
	cp -R "$DEMO_WORLD/." "$copy"
	(
		# shellcheck disable=SC2329 # exported, for world-exec's bash to take
		sed() { echo /elsewhere; }
		export -f sed
		[ "$("$copy/bin/world-exec" printenv HOME)" = "$copy/home" ] ||
			fail "copy: under an exported sed, the copy's HOME isn't its own"
	)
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

# Runs claude.sh in claude_home, whose native Claude Code is a stand-in,
# with the world DEMO_CLAUDE_WORLD names $1 and the variables after it, its
# output in claude.out there. A stand-in security first on its PATH notes
# any call in security.called there.
run_claude() {
	local world="$1"
	shift
	env -u DEMO_CLAUDE HOME="$claude_home" DEMO_CLAUDE_WORLD="$world" PATH="$claude_home/bin:$PATH" "$@" \
		"$here/claude.sh" </dev/null >"$claude_home/claude.out" 2>&1
}

# Fails unless claude.sh, with DEMO_CLAUDE_WORLD the folder $2 and the
# variables after it, stops saying $1, before the stand-in Claude Code
# starts, and leaves the folder as it was.
expect_claude_stops() {
	local says="$1" folder="$2" before
	shift 2
	before="$(fingerprint "$folder")"
	! run_claude "$folder" "$@" || fail "claude: claude.sh opened the session in $folder"
	grep -qF -- "$says" "$claude_home/claude.out" ||
		fail "claude: claude.sh stopped at $folder without saying '$says':"$'\n'"$(cat "$claude_home/claude.out")"
	[ ! -e "$claude_home/record" ] || fail "claude: Claude Code started in $folder"
	[ "$(fingerprint "$folder")" = "$before" ] || fail "claude: claude.sh changed $folder"
}

# claude.sh opens Claude Code, a stand-in recording what it was given, in
# a world of its own with a stand-in terrace: no argument, no descriptor
# past stderr and no CLAUDE_CODE_OAUTH_TOKEN variable, no keychain asked,
# and the world's tools first on the PATH of a login bash, zsh and sh.
# Where world.sh refuses the folder, or fails to build, it stops before
# anything starts.
check_claude() {
	local session record shell tools want line refused failed
	new_folder claude_home
	new_folder session
	(DEMO_WORLD="$session" && world applied)
	# shellcheck disable=SC2016 # expanded by the stand-in
	printf '#!/bin/sh\n[ "$1" = claude ]\n' >"$session/bin/terrace"
	chmod +x "$session/bin/terrace"
	record="$claude_home/record"
	mkdir -p "$claude_home/.local/bin" "$claude_home/bin"
	printf '#!/bin/sh\necho "$*" >>"%s"\nexit 1\n' "$claude_home/security.called" >"$claude_home/bin/security"
	chmod +x "$claude_home/bin/security"
	# shellcheck disable=SC2016 # expanded by the stand-in
	printf '%s\n' '#!/bin/bash' '{' \
		'echo "args=$*"' 'echo "pwd=$PWD"' 'env | sed "s/^/env:/"' \
		'for fd in 3 4 5 6 7 8 9; do [ ! -e "/dev/fd/$fd" ] || echo "open=$fd"; done' \
		'for shell in bash zsh sh; do' \
		'	"/bin/$shell" -l -c "command -v terrace terragrunt tofu git" | sed "s/^/$shell:/"' \
		'done' \
		"} >'$record'" >"$claude_home/.local/bin/claude"
	chmod +x "$claude_home/.local/bin/claude"

	run_claude "$session" || fail "claude: claude.sh failed:"$'\n'"$(cat "$claude_home/claude.out")"
	[ -f "$record" ] || fail "claude: claude.sh didn't start Claude Code"
	want="$session/bin/terrace"$'\n'"$session/bin/terragrunt"$'\n'"$session/bin/tofu"$'\n'"$session/bin/git"
	for shell in bash zsh sh; do
		tools="$(sed -n "s/^$shell://p" "$record")"
		[ "$tools" = "$want" ] || fail "claude: a login $shell's PATH in the session finds:"$'\n'"$tools"
	done
	grep -qxF "args=" "$record" || fail "claude: claude.sh passed Claude Code arguments: $(grep '^args=' "$record")"
	! grep -q '^open=' "$record" || fail "claude: claude.sh passed Claude Code descriptors past stderr"
	! grep -q '^env:CLAUDE_CODE_OAUTH_TOKEN' "$record" || fail "claude: claude.sh set a CLAUDE_CODE_OAUTH_TOKEN variable"
	[ ! -e "$claude_home/security.called" ] || fail "claude: claude.sh ran security: $(cat "$claude_home/security.called")"
	! grep -qw security "$here/claude.sh" || fail "claude: claude.sh names security, the keychain's tool"
	for line in "env:HOME=$session/home" "env:USER=demo" "pwd=$session/home/infra" "env:SHELL=/bin/bash"; do
		grep -qxF -- "$line" "$record" || fail "claude: the session lacks $line"
	done
	rm -- "$record"

	new_folder refused
	touch "$refused/foreign"
	expect_claude_stops "holds something other than a demo world" "$refused"
	rm -- "$refused/foreign"
	# In the caller's home, where mise finds its tools and trust, and Go its
	# toolchain but for the one named.
	new_folder failed
	expect_claude_stops "building terrace failed" "$failed" \
		HOME="$HOME" DEMO_CLAUDE="$claude_home/.local/bin/claude" GOTOOLCHAIN=bogus
	empty_claude_home
}

# The gates the demo's files pass before a merge: shellcheck on the
# scripts, and the estate, the change and the catalog as OpenTofu and
# Terragrunt format them. The tools are mise.toml's.
check_lint() {
	local root tool path shellcheck tofu terragrunt part
	root="$(dirname -- "$here")"
	for tool in shellcheck tofu terragrunt; do
		path="$(mise -C "$root" which "$tool")" || fail "lint: mise has no $tool: run 'mise install' in $root"
		printf -v "$tool" '%s' "$path"
	done
	(cd -- "$root" && "$shellcheck" -x demo/*.sh demo/world-exec demo/estate/.demo/hold) || fail "lint: shellcheck failed"
	"$tofu" fmt -check -recursive "$here/estate" "$here/change" "$here/catalog" || fail "lint: tofu fmt would change the files above"
	for part in estate change catalog; do
		"$terragrunt" hcl fmt --check --working-dir "$here/$part" || fail "lint: terragrunt hcl fmt would change $part"
	done
}

for check in "${checks[@]}"; do
	case "$check" in
	output-change) check_output_change ;;
	*) "check_$check" ;;
	esac
	echo "check.sh: $check ok"
done

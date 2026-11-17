#!/usr/bin/env bash
# Record the review tapes: every state a change passes through caught in a
# screenshot, for Lee to look at before review. They make no art: their
# screenshots go to demo/out/review/<tape>/, never committed. vhs is given a
# TMPDIR in demo/out, as record.sh gives it, and a tape's old screenshots are
# deleted first, so a recording that fails without a word leaves none behind.
#
# vhs's browser reaches ttyd over loopback: run this with an agent's
# sandbox off.
#
# Usage:  demo/review.sh                every review tape
#         demo/review.sh plan apply     the review tapes named
# shellcheck source=demo/env.sh
source "$(dirname -- "$0")/env.sh" || exit 1
demo_clean_shell "$0" "$@"
set -euo pipefail

cd -P -- "$(dirname -- "$0")/.."

names=("$@")
if [ ${#names[@]} -eq 0 ]; then
	for tape in demo/review/*.tape; do
		[ -e "$tape" ] || continue
		names+=("$(basename "$tape" .tape)")
	done
fi
[ ${#names[@]} -gt 0 ] || {
	echo "no review tapes in demo/review/ to record" >&2
	exit 1
}

mkdir -p demo/out/.vhs
for name in "${names[@]}"; do
	case "$name" in
	*/* | *..* | '')
		echo "no review tape named '$name'" >&2
		exit 1
		;;
	esac
	[ -f "demo/review/$name.tape" ] || {
		echo "no tape demo/review/$name.tape" >&2
		exit 1
	}
	rm -rf "demo/out/review/$name"
	mkdir -p "demo/out/review/$name"
	TMPDIR="$PWD/demo/out/.vhs" vhs --quiet "demo/review/$name.tape"
	shots=(demo/out/review/"$name"/*.png)
	[ -e "${shots[0]}" ] || {
		echo "demo/review/$name.tape took no screenshot" >&2
		exit 1
	}
	printf '%s\n' "${shots[@]}"
done

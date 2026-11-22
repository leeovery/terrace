package listview_test

import (
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// prodUnits are acme-prod/production's units as the frames list them, a
// line each: folder, unit, how long ago it was last applied and by which
// run, "-" for never, and its counts in k7f2's plan, where it has any.
const prodUnits = `
platform vpc 9w b81c
platform kms 9w b81c
platform logs 6w q0d3
platform dns 9w b81c
platform ecr 3w h5n2 +1
platform endpoints 9w b81c +2
platform cluster 2w v7e4 ~1
platform nodes 2w v7e4 ~2
api secrets 2w v7e4
api database 3d n4p8 +1 ~2 ±1
api cache 3d n4p8 ~1
api queue 12d x2w6 +2
api bucket 5w m1r5
api service 1h f9t1 ~2
api alb 3d n4p8 ~1 -1
api dns 5w m1r5 +1 -1
web certs 7w z8a2
web waf 7w z8a2
web bucket 4d c6y0 ~1
web cdn 4d c6y0 ~1
web service 2h u3k9 ~1
web dns 5w m1r5 ~1
data bucket 2h u3k9 ~1 ←1
data stream - - +3
data database 9d j4s7
data warehouse 9d j4s7 ~1
data etl - - +2
data catalog 9d j4s7
data backups 5w m1r5
data alarms 9d j4s7 +4
auth secrets 6d g2l8
auth pool 6d g2l8 ~1
auth dns 5w m1r5
auth lambda 6d g2l8 ~1
auth alarms 6d g2l8
ops budgets 8w w9c1
ops sns - - +1
ops iam 1w e5b3 ~2
ops alarms 1w e5b3 ~1
ops dashboards 1w e5b3
`

// stagingUnits and sharedUnits are the other accounts' units: folder and
// unit, each applied two days ago.
const (
	stagingUnits = `platform vpc,platform cluster,platform nodes,platform ecr,api database,api cache,api queue,api service,` +
		`api alb,api dns,web bucket,web cdn,web service,web dns,data bucket,data database,data stream,data etl`
	sharedUnits = `dns zones,ecr repos,iam sso,network transit,logs archive`
)

// frameUnits are the frames' 63 units (ls-*), at 14:11: k7f2 waits on its
// plan of acme-prod/production; m3q9 plans acme-staging/staging/api; the
// drift on api/database; network/transit left out by its exclude block.
func frameUnits() []lists.Unit {
	now := listedAt.Now
	var out []lists.Unit
	for line := range strings.Lines(strings.TrimSpace(prodUnits)) {
		f := strings.Fields(line)
		u := lists.Unit{Path: path("acme-prod/production/" + f[0] + "/eu-west-1/" + f[1]), Tier: "production"}
		if f[2] != "-" {
			u.LastApply = &runs.Apply{At: now.Add(-ago(f[2])), Run: seam.Code(f[3]), Verb: config.VerbApply, State: seam.StateDone}
		}
		if len(f) > 4 {
			t := counts(f[4:])
			u.Holding = []runs.Holding{{Run: "k7f2", Verb: config.VerbApply, State: seam.StateWaiting, Totals: &t}}
		}
		if f[0] == "api" && f[1] == "database" {
			u.Drift = &runs.Drift{Resources: []string{"aws_security_group.db"}, Run: "k7f2", At: now}
		}
		out = append(out, u)
	}
	for _, account := range []struct{ root, tier, units string }{
		{"acme-staging/staging", "staging", stagingUnits}, {"acme-shared/shared", "shared", sharedUnits},
	} {
		for pair := range strings.SplitSeq(account.units, ",") {
			f := strings.Fields(pair)
			u := lists.Unit{Path: path(account.root + "/" + f[0] + "/eu-west-1/" + f[1]), Tier: config.TierName(account.tier),
				LastApply: &runs.Apply{At: now.Add(-ago("2d")), Verb: config.VerbApply, State: seam.StateDone}}
			if account.tier == "staging" && f[0] == "api" {
				u.Holding = []runs.Holding{{Run: "m3q9", Verb: config.VerbPlan, State: seam.StatePlanning}}
			}
			if f[1] == "transit" {
				u.Excluded = &runs.Excluded{Reason: "exclude block", Run: "b6m3"}
			}
			out = append(out, u)
		}
	}
	return out
}

// ago reads an age as the frames write one, 9w or 12d, a little past its
// whole unit.
func ago(s string) time.Duration {
	units := map[byte]time.Duration{'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil {
		panic(err)
	}
	return time.Duration(n)*units[s[len(s)-1]] + 10*time.Minute
}

// counts reads counts as the frames write them, +1 ~2 ±1.
func counts(fields []string) seam.Totals {
	var t seam.Totals
	for _, f := range fields {
		r := []rune(f)
		n, err := strconv.Atoi(string(r[1:]))
		if err != nil {
			panic(err)
		}
		switch r[0] {
		case '+':
			t.Add = n
		case '~':
			t.Change = n
		case '±':
			t.Replace = n
		case '-':
			t.Destroy = n
		case '←':
			t.Import = n
		}
	}
	return t
}

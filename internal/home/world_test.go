package home_test

import (
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/unit"
)

// The frames' moments: home at 14:10, k7f2 waiting on its question and
// m3q9 planning; and at 14:31, nothing going (home-idle-*).
var (
	at1410 = seamtest.At(14, 10, 0)
	at1431 = seamtest.At(14, 31, 0)
)

func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}

// prodUnits are acme-prod/production's units as the frames have them, a
// line each, in discovery's order: folder, unit, how long ago it was last
// applied and by which run, "-" for never, and its counts in k7f2's plan,
// where it has any. api's come with database first, as the frames list
// them.
const prodUnits = `
platform vpc 9w b81c
platform kms 9w b81c
platform logs 6w q0d3
platform dns 9w b81c
platform ecr 3w h5n2 +1
platform endpoints 9w b81c +2
platform cluster 2w v7e4 ~1
platform nodes 2w v7e4 ~2
api database 3d n4p8 +1 ~2 ±1
api alb 3d n4p8 ~1 -1
api bucket 5w m1r5
api cache 3d n4p8 ~1
api dns 5w m1r5 +1 -1
api queue 12d x2w6 +2
api secrets 2w v7e4
api service 1h f9t1 ~2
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

// The levels of the frames' tiers.
var levels = map[config.TierName]seam.TierLevels{
	"production": {Apply: config.LevelHuman, Destroy: config.LevelHuman},
	"staging":    {Apply: config.LevelAllow, Destroy: config.LevelHuman},
	"shared":     {Apply: config.LevelHuman, Destroy: config.LevelHuman},
}

func prod(name string) unit.Path {
	folder, u, _ := strings.Cut(name, "/")
	return path("acme-prod/production/" + folder + "/eu-west-1/" + u)
}

// needs are the units the frames say api/database reads from, and is read
// by.
var needs = map[string][]string{
	"api/database": {"platform/kms", "platform/vpc"},
	"api/service":  {"api/database"},
	"ops/alarms":   {"api/database"},
}

// frameUnits are the frames' 63 units at now: k7f2 waits on its plan of
// acme-prod/production; m3q9 plans acme-staging/staging/api; the drift on
// api/database; network/transit left out by its exclude block.
func frameUnits(now time.Time) []lists.Unit {
	var out []lists.Unit
	for line := range strings.Lines(strings.TrimSpace(prodUnits)) {
		f := strings.Fields(line)
		u := lists.Unit{Path: prod(f[0] + "/" + f[1]), Tier: "production", Levels: levels["production"]}
		if f[2] != "-" {
			u.LastApply = &runs.Apply{At: now.Add(-ago(f[2])), Run: seam.Code(f[3]), Verb: config.VerbApply, State: seam.StateDone}
		}
		if len(f) > 4 {
			t := counts(f[4:])
			u.Holding = []runs.Holding{{Run: "k7f2", Verb: config.VerbApply, State: seam.StateWaiting, Totals: &t}}
		}
		if f[0] == "api" && f[1] == "database" {
			u.Drift = &runs.Drift{Resources: []string{"aws_security_group.db"}, Run: "k7f2", At: seamtest.At(14, 2, 0)}
		}
		for _, n := range needs[f[0]+"/"+f[1]] {
			u.Needs = append(u.Needs, prod(n))
		}
		out = append(out, u)
	}
	for _, account := range []struct{ root, tier, units string }{
		{"acme-staging/staging", "staging", stagingUnits}, {"acme-shared/shared", "shared", sharedUnits},
	} {
		for pair := range strings.SplitSeq(account.units, ",") {
			f := strings.Fields(pair)
			tier := config.TierName(account.tier)
			u := lists.Unit{Path: path(account.root + "/" + f[0] + "/eu-west-1/" + f[1]), Tier: tier,
				LastApply: &runs.Apply{At: now.Add(-ago("2d")), Verb: config.VerbApply, State: seam.StateDone},
				Levels:    levels[tier]}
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
	units := map[byte]time.Duration{'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour, 'm': time.Minute}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil {
		panic(err)
	}
	return time.Duration(n)*units[s[len(s)-1]] + 10*time.Second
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
		case '→':
			t.Move = n
		case '⊖':
			t.Forget = n
		}
	}
	return t
}

// started is a run's start: code, verb and target, who, and its units,
// each named by its path from the target.
func started(code seam.Code, verb config.Verb, target string, by seam.By, units ...string) seam.RunStarted {
	run := seam.RunStarted{Code: code, Verb: verb, Target: path(target), By: by, Count: len(units)}
	for _, u := range units {
		run.Units = append(run.Units, seam.Unit{Path: path(target + "/" + u), Name: u})
	}
	return run
}

// applied are results, each unit applied.
func applied(run seam.RunStarted) []seam.Result {
	out := make([]seam.Result, len(run.Units))
	for i, u := range run.Units {
		out[i] = seam.Result{Unit: u.Path, Outcome: seam.OutcomeApplied, Round: 1}
	}
	return out
}

// done is a run done between start and end, applying t.
func done(run seam.RunStarted, start, end time.Time, t seam.Totals) listview.Run {
	return listview.Run{Target: run.Target.String(), RunStarted: run, StartedAt: start, State: seam.StateDone, EndedAt: end,
		Finished: &seam.RunFinished{End: seam.StateDone, Results: applied(run), Totals: t}}
}

// change is a change of kind to address, its attributes named.
func change(kind seam.ChangeKind, address string, attrs ...string) seam.Change {
	c := seam.Change{Kind: kind, Address: address}
	for _, a := range attrs {
		c.Attributes = append(c.Attributes, seam.Attribute{Name: a})
	}
	return c
}

// k7f2 waits on its round 1 question at 14:10: planned at 14:02, its
// click and sign-in needed by 15:02, with a red flag and three amber.
func k7f2() listview.Run {
	run := started("k7f2", config.VerbApply, "acme-prod/production", seam.ByAgent, "api/eu-west-1/database")
	summary := &seam.Summary{Round: 1, Rounds: 1, PlannedAt: seamtest.At(14, 2, 0), ExpiresAt: seamtest.At(15, 2, 0),
		Needs: seam.NeedClickAndSignin,
		Flags: []seam.Flag{{Level: seam.FlagLevelRed}, {Level: seam.FlagLevelAmber}, {Level: seam.FlagLevelAmber}, {Level: seam.FlagLevelAmber}},
		Units: []seam.UnitChanges{{Unit: prod("api/database"), Changes: []seam.Change{
			change(seam.ChangeKindAdd, "aws_db_parameter_group.pg16"),
			change(seam.ChangeKindChange, "aws_security_group.db", "ingress"),
			change(seam.ChangeKindReplace, "aws_db_instance.main", "engine_version", "parameter_group_name"),
			change(seam.ChangeKindChange, "aws_iam_role_policy.snapshot_export", "policy"),
		}}}}
	return listview.Run{Target: "acme-prod/production", RunStarted: run, StartedAt: seamtest.At(14, 0, 0),
		State: seam.StateWaiting, Needs: seam.NeedClickAndSignin, ExpiresAt: summary.ExpiresAt, Summary: summary}
}

// m3q9 is the agent's plan of acme-staging/staging/api, 4 of its 6 units
// planned, 1m 12s in at 14:10.
func m3q9() listview.Run {
	run := started("m3q9", config.VerbPlan, "acme-staging/staging/api", seam.ByAgent,
		"database", "cache", "queue", "service", "alb", "dns")
	return listview.Run{Target: "acme-staging/staging/api", RunStarted: run, StartedAt: seamtest.At(14, 8, 48),
		State: seam.StatePlanning, Progress: &seam.Progress{Phase: seam.PhasePlan, Round: 1, Done: 4, Total: 6}}
}

// earlier are today's runs that ended before 14:10, newest first, then
// the runs of days before, which last applied acme-prod/production's units.
func earlier() []listview.Run {
	f9t1 := started("f9t1", config.VerbApply, "acme-prod/production/api/service", seam.ByYou, "service")
	u3k9 := started("u3k9", config.VerbApply, "acme-prod/production", seam.ByAgent, "web/service", "data/bucket", "api/cache")
	h3w8 := started("h3w8", config.VerbApply, "acme-shared/shared", seam.ByAgent, "dns/zones", "iam/sso")
	w2j5 := started("w2j5", config.VerbDestroy, "acme-staging/staging/web/cdn", seam.ByAgent, "cdn")
	d8x3 := started("d8x3", config.VerbApply, "acme-staging/staging/data", seam.ByAgent, "etl", "bucket", "stream")
	failed := applied(d8x3)
	failed[0].Outcome = seam.OutcomeFailed
	u3k9Done := done(u3k9, seamtest.At(12, 6, 0), seamtest.At(12, 14, 0), seam.Totals{Change: 2})
	u3k9Done.Finished.Results = u3k9Done.Finished.Results[:2]
	out := []listview.Run{
		done(f9t1, seamtest.At(13, 7, 0), seamtest.At(13, 9, 0), seam.Totals{Change: 2}),
		u3k9Done,
		{Target: "acme-shared/shared", RunStarted: h3w8, StartedAt: seamtest.At(11, 20, 0), State: seam.StateExpired,
			EndedAt: seamtest.At(12, 21, 0), Summary: planned(seam.Totals{Add: 1, Change: 2, Move: 1, Forget: 1}),
			Finished: &seam.RunFinished{End: seam.StateExpired}},
		{Target: "acme-staging/staging/web/cdn", RunStarted: w2j5, StartedAt: seamtest.At(10, 39, 0), State: seam.StateCancelled,
			EndedAt: seamtest.At(10, 43, 0), Cancel: &record.Cancel{Requested: seam.CancelRequested{By: seam.ByYou}, At: seamtest.At(10, 42, 0)},
			Finished: &seam.RunFinished{End: seam.StateCancelled, Results: applied(w2j5), Totals: seam.Totals{Destroy: 3}}},
		{Target: "acme-staging/staging/data", RunStarted: d8x3, StartedAt: seamtest.At(9, 51, 0), State: seam.StateFailed,
			EndedAt: seamtest.At(9, 58, 0), Finished: &seam.RunFinished{End: seam.StateFailed, Results: failed, Totals: seam.Totals{Add: 4, Change: 1}}},
	}
	days := []struct {
		code   seam.Code
		folder string
		by     seam.By
		age    string
		units  int
		totals string
	}{
		{"n4p8", "api", seam.ByAgent, "3d", 3, "~3"}, {"c6y0", "web", seam.ByYou, "4d", 2, "~2"},
		{"g2l8", "auth", seam.ByAgent, "6d", 4, "+1 ~3"}, {"e5b3", "ops", seam.ByAgent, "1w", 3, "+2 ~1"},
		{"j4s7", "data", seam.ByYou, "9d", 4, "+3 ~2"},
	}
	for _, d := range days {
		var units []string
		for i := range d.units {
			units = append(units, "u"+strconv.Itoa(i))
		}
		run := started(d.code, config.VerbApply, "acme-prod/production/"+d.folder, d.by, units...)
		start := at1410.Add(-ago(d.age))
		out = append(out, done(run, start, start.Add(5*time.Minute), counts(strings.Fields(d.totals))))
	}
	x2w6 := started("x2w6", config.VerbApply, "acme-prod/production/api/queue", seam.ByAgent, "queue")
	start := at1410.Add(-ago("12d"))
	return append(out, done(x2w6, start, start.Add(2*time.Minute), seam.Totals{Add: 2}))
}

// planned is a summary whose plan changes as t counts, in one unit.
func planned(t seam.Totals) *seam.Summary {
	var changes []seam.Change
	for _, k := range seam.ChangeKinds() {
		for range t.Of(k) {
			changes = append(changes, seam.Change{Kind: k, Address: "terraform_data.x"})
		}
	}
	return &seam.Summary{Round: 1, Rounds: 1, Units: []seam.UnitChanges{{Unit: path("x"), Changes: changes}}}
}

// login is the login of the account of p's name, its folder's, through p.
func login(p lists.Profile) home.Login {
	name := string(p.Profile)
	acc := listview.Account{Name: account.Name(name), Dir: path(name), Profiles: []lists.Profile{p}}
	return home.LoginOf(acc, listview.When{Now: at1410, Zone: seamtest.Zone})
}

// signedIn, signedOut and deleting are a profile of name: signed in;
// signed out; and signed in, with credentials that can delete.
func signedIn(name string) lists.Profile {
	return lists.Profile{Profile: config.ProfileName(name), Login: lists.Login{SignedIn: true}}
}

func signedOut(name string) lists.Profile {
	return lists.Profile{Profile: config.ProfileName(name), Login: lists.Login{Command: "aws sso login --profile " + name}}
}

func deleting(name string) lists.Profile {
	p := signedIn(name)
	p.Write.CanDelete = cloud.CanDeleteYes
	return p
}

// logins are the frames' logins: acme-shared signed out.
func logins() []home.Login {
	return []home.Login{login(signedIn("acme-prod")), login(signedIn("acme-staging")), login(signedOut("acme-shared"))}
}

// homeWorld is home at 14:10 (home-*).
func homeWorld() home.World {
	return home.World{
		Repo: "~/infra", RootName: "infra", Units: frameUnits(at1410),
		Accounts: []unit.Path{path("acme-prod"), path("acme-staging"), path("acme-shared")},
		Going:    []listview.Run{k7f2(), m3q9()}, Recent: earlier(), Logins: logins(), Zone: seamtest.Zone,
	}
}

// signedWorld is home at 14:10 with every account signed in, acme-prod's
// everyday credentials able to delete (home-signed-*).
func signedWorld() home.World {
	w := homeWorld()
	w.Logins = []home.Login{login(deleting("acme-prod")), login(signedIn("acme-staging")), login(signedIn("acme-shared"))}
	return w
}

// checkingWorld is home at 14:10 as its logins are first being checked
// (home-checking-*, decision 85).
func checkingWorld() home.World {
	w := homeWorld()
	w.Logins, w.CheckingLogins = nil, true
	return w
}

// findingWorld is home at 14:10 while discovery runs in ~/infra, over the 41
// units the last discovery kept (home-finding-*, decision 76).
func findingWorld() home.World {
	w := homeWorld()
	var found []lists.Unit
	prodFound, stagingFound := 0, 0
	for _, u := range w.Units {
		switch {
		case u.Path.Under(path("acme-prod")) && prodFound < 25:
			found = append(found, u)
			prodFound++
		case u.Path.Under(path("acme-staging")) && stagingFound < 16:
			found = append(found, u)
			stagingFound++
		}
	}
	w.Units, w.Finding = found, true
	w.Accounts = w.Accounts[:2]
	return w
}

// idleWorld is home at 14:31: k7f2 done, m3q9 planned, nothing going; the
// api units k7f2 applied applied again (home-idle-*).
func idleWorld() home.World {
	w := homeWorld()
	later := map[string]string{"database": "10m", "service": "9m", "dns": "11m", "alb": "12m", "cache": "13m", "queue": "18m"}
	for i, u := range w.Units {
		w.Units[i].Holding, w.Units[i].Drift = nil, nil
		if age, ok := later[u.Path.Base()]; ok && u.Path.Under(path("acme-prod/production/api")) {
			w.Units[i].LastApply = &runs.Apply{At: at1431.Add(-ago(age)), Run: "k7f2", Verb: config.VerbApply, State: seam.StateDone}
		}
	}
	k := k7f2()
	k.State, k.EndedAt, k.Rounds, k.ExpiresAt = seam.StateDone, seamtest.At(14, 26, 0), 2, time.Time{}
	k.Finished = &seam.RunFinished{End: seam.StateDone, Totals: seam.Totals{Add: 17, Change: 20, Replace: 1, Destroy: 2, Import: 1}}
	for i, u := range []string{"database", "dns", "alb", "cache", "queue", "service"} {
		k.Finished.Results = append(k.Finished.Results, seam.Result{Unit: prod("api/" + u), Outcome: seam.OutcomeApplied, Round: 1 + i/5})
	}
	m := m3q9()
	m.State, m.EndedAt, m.Progress = seam.StateDone, seamtest.At(14, 12, 0), nil
	m.StartedAt = seamtest.At(14, 8, 0)
	m.Summary = planned(seam.Totals{Add: 1, Change: 3})
	m.Finished = &seam.RunFinished{End: seam.StateDone}
	w.Going, w.Recent = nil, append([]listview.Run{k, m}, earlier()...)
	return w
}

package listview_test

import (
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/unit"
)

// The frames' runs are listed at 14:11, just after the click on k7f2.
var listedAt = listview.When{Now: seamtest.At(14, 11, 0), Zone: seamtest.Zone}

func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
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

// todaysRuns are the frames' runs at 14:11 (runs-*): a run of each state,
// waiting, planning, done, expired, cancelled and failed, newest first.
func todaysRuns() []listview.Run {
	k7f2 := seamtest.K7F2Started()
	k7f2.Target = path("acme-prod/production")
	m3q9 := started("m3q9", config.VerbPlan, "acme-staging/staging/api", seam.ByAgent,
		"database", "cache", "queue", "service", "alb", "dns")
	f9t1 := started("f9t1", config.VerbApply, "acme-prod/production/api/service", seam.ByYou, "service")
	u3k9 := started("u3k9", config.VerbApply, "acme-prod/production", seam.ByAgent, "web/service", "data/bucket", "api/cache")
	h3w8 := started("h3w8", config.VerbApply, "acme-shared/shared", seam.ByAgent, "dns/zones", "iam/sso")
	w2j5 := started("w2j5", config.VerbDestroy, "acme-staging/staging/web/cdn", seam.ByAgent, "cdn")
	d8x3 := started("d8x3", config.VerbApply, "acme-staging/staging/data", seam.ByAgent, "etl", "bucket", "stream")
	d8x3.Units[0].Name = "data/etl" // as the frame names it
	failed := applied(d8x3)
	failed[0].Outcome = seam.OutcomeFailed
	return []listview.Run{
		{Target: "acme-prod/production",
			RunStarted: k7f2, StartedAt: seamtest.At(14, 0, 0), State: seam.StateSigningIn, Needs: seam.NeedClickAndSignin,
			Summary: planned(seam.Totals{Add: 17, Change: 20, Replace: 1, Destroy: 2, Import: 1})},
		{Target: "acme-staging/staging/api", Progress: &seam.Progress{Phase: seam.PhasePlan, Round: 1, Done: 5, Total: 6},
			RunStarted: m3q9, StartedAt: seamtest.At(14, 8, 0), State: seam.StatePlanning},
		{Target: "acme-prod/production/api/service",
			RunStarted: f9t1, StartedAt: seamtest.At(13, 7, 0), State: seam.StateDone, EndedAt: seamtest.At(13, 9, 0),
			Finished: &seam.RunFinished{End: seam.StateDone, Results: applied(f9t1), Totals: seam.Totals{Change: 2}}},
		{Target: "acme-prod/production",
			RunStarted: u3k9, StartedAt: seamtest.At(12, 6, 0), State: seam.StateDone, EndedAt: seamtest.At(12, 14, 0),
			Finished: &seam.RunFinished{End: seam.StateDone, Results: applied(u3k9)[:2], Totals: seam.Totals{Change: 2},
				Unchanged: []unit.Path{u3k9.Units[2].Path}}},
		{Target: "acme-shared/shared",
			RunStarted: h3w8, StartedAt: seamtest.At(11, 20, 0), State: seam.StateExpired, EndedAt: seamtest.At(12, 21, 0),
			Summary:  planned(seam.Totals{Add: 1, Change: 2, Move: 1, Forget: 1}),
			Finished: &seam.RunFinished{End: seam.StateExpired}},
		{Target: "acme-staging/staging/web/cdn",
			RunStarted: w2j5, StartedAt: seamtest.At(10, 39, 0), State: seam.StateCancelled, EndedAt: seamtest.At(10, 43, 0),
			Cancel:   &record.Cancel{Requested: seam.CancelRequested{By: seam.ByYou}, At: seamtest.At(10, 42, 0)},
			Finished: &seam.RunFinished{End: seam.StateCancelled, Results: applied(w2j5), Totals: seam.Totals{Destroy: 3}}},
		{Target: "acme-staging/staging/data",
			RunStarted: d8x3, StartedAt: seamtest.At(9, 51, 0), State: seam.StateFailed, EndedAt: seamtest.At(9, 58, 0),
			Finished: &seam.RunFinished{End: seam.StateFailed, Results: failed, Totals: seam.Totals{Add: 4, Change: 1}}},
	}
}

// lastNight is the repo's last run the morning after the frames' day
// (runs-empty-*): k7f2, done at 14:26, listed 19 hours on.
func lastNight() (*flow.LastRun, listview.When) {
	last := &flow.LastRun{Code: "k7f2", Verb: config.VerbApply, Target: "acme-prod/production",
		State: seam.StateDone, At: seamtest.At(14, 26, 2)}
	return last, listview.When{Now: last.At.Add(19*time.Hour + 30*time.Minute), Zone: seamtest.Zone}
}

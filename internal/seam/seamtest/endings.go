package seamtest

import (
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// K7F2Rejected is k7f2 rejected at its question at 14:10 (rejected-*).
func K7F2Rejected() Run {
	s := &script{}
	run := K7F2Started()
	k7f2Plans(s, run)
	k7f2Asks(s)
	at := At(14, 10, 0)
	s.at(at, seam.Answered{
		Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerRejected, By: seam.ByYou, Via: seam.ViaTerminal,
	})
	s.at(at, seam.RunFinished{
		End: seam.StateRejected, Round: 1, Rounds: 2, Duration: at.Sub(k7f2Started),
		Next: seam.Steps(run, seam.EndKinds(seam.StateRejected, config.VerbApply)...),
	})
	return s.run(k7f2Shown)
}

// K7F2Cancel is when c at Ctrl-C's question cancels k7f2, 6m 41s into its
// apply (cancelled-*).
var K7F2Cancel = At(14, 17, 50)

// k7f2Finishing are the units k7f2 runs as it's cancelled, which finish
// what they started, in the order they finish.
var k7f2Finishing = []timed{
	mt("data/warehouse", 2, 31), mt("ops/iam", 2, 6), mt("web/cdn", 4, 47), mt("api/database", 9, 52),
}

// K7F2Cancelled is k7f2 cancelled 6m 41s into its apply: the units running
// finish, no more start, and the run closes.
func K7F2Cancelled() Run {
	s := &script{}
	run := K7F2Started()
	plan := k7f2Plan()
	k7f2Plans(s, run)
	k7f2Asks(s)
	k7f2Clicked(s)
	k7f2ApplyBegins(s)
	s.at(K7F2Cancel, seam.CancelRequested{By: seam.ByYou, Via: seam.ViaTerminal})
	at := K7F2Cancel
	for _, u := range k7f2Finishing {
		at = later(at.Add(time.Second), k7f2RunningSince(u.unit).Add(u.took))
		s.at(at, seam.UnitApplied{Unit: k7f2Path(u.unit), Round: 1, Changes: plan[u.unit], Duration: u.took})
	}
	end := seam.RunFinished{End: seam.StateCancelled, Round: 1, Rounds: 2, Duration: 9*time.Minute + 52*time.Second}
	applied := map[string]bool{}
	for _, u := range append(append([]timed{}, k7f2Applied...), k7f2Finishing...) {
		applied[u.unit] = true
	}
	for _, n := range k7f2Names() {
		changes, ok := plan[n]
		p := k7f2Path(n)
		switch {
		case !ok:
			end.Unchanged = append(end.Unchanged, p)
		case applied[n]:
			end.Results = append(end.Results, seam.Result{Unit: p, Outcome: seam.OutcomeApplied, Round: 1, Applied: len(changes), Planned: len(changes)})
			end.Totals = end.Totals.Plus(seam.Count(changes))
		case n == "data/etl":
			end.Results = append(end.Results, seam.Result{Unit: p, Outcome: seam.OutcomeNotReached, Round: 2, Planned: len(changes), Unreached: seam.StateCancelled})
		default:
			end.Results = append(end.Results, seam.Result{Unit: p, Outcome: seam.OutcomeCancelled, Round: 1, Planned: len(changes)})
		}
	}
	end.Next = seam.Steps(run, seam.EndKinds(seam.StateCancelled, config.VerbApply)...)
	s.at(at.Add(time.Second), end)
	return s.run(k7f2Shown)
}

// k7f2RunningSince is when a unit running 6m 41s into k7f2's apply
// started.
func k7f2RunningSince(name string) time.Time {
	for _, r := range k7f2Applying {
		if r.unit == name {
			return r.started
		}
	}
	return k7f2ApplyBegan
}

// k7f2PlanStarted is k7f2 as Lee's plan, whose close offers to apply it.
func k7f2PlanStarted() seam.RunStarted {
	run := K7F2Started()
	run.Verb, run.By = config.VerbPlan, seam.ByYou
	return run
}

// K7F2Offer is k7f2 as Lee's plan of acme-prod/production: planned, with
// its offer to apply its own saved plan standing (plan-offer-*).
func K7F2Offer() Run {
	s := &script{}
	k7f2Plans(s, k7f2PlanStarted())
	k7f2Summarised(s)
	return s.run(k7f2Shown)
}

// K7F2Withdrawn is k7f2's offer an hour on: its plan expired at 15:02, so
// the offer is withdrawn and the run closes (plan-withdrawn-*).
func K7F2Withdrawn() Run {
	s := &script{}
	run := k7f2PlanStarted()
	k7f2Plans(s, run)
	k7f2Summarised(s)
	at := At(15, 2, 0)
	s.at(at, seam.Answered{Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerExpired})
	s.at(at, seam.RunFinished{
		End: seam.StateExpired, Round: 1, Rounds: 2, Duration: at.Sub(k7f2Started),
		Next: seam.Steps(run, seam.EndKinds(seam.StateExpired, config.VerbPlan)...),
	})
	return s.run(k7f2Shown)
}

// planEvery has a run plan each of names in turn from at, a second apart,
// changes as plan gives them, and is when the last was planned.
func planEvery(s *script, names []string, at time.Time, pathOf func(string) unit.Path, plan map[string][]seam.Change) time.Time {
	for _, n := range names {
		p := pathOf(n)
		s.at(at, seam.UnitStarted{Unit: p, Phase: seam.PhasePlan, Round: 1})
		s.plannedAt(p, at, time.Second, plan[n])
		at = at.Add(time.Second)
	}
	return at
}

// summed is the summary of a round planned at planned, expiring an hour
// on, of plan over names: the units it changes, in their order, each of
// which it applies, and the rest unchanged.
func summed(names []string, pathOf func(string) unit.Path, plan map[string][]seam.Change, planned time.Time, needs seam.Need) seam.Summary {
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: planned, ExpiresAt: planned.Add(time.Hour), Needs: needs}
	for _, n := range names {
		if changes, ok := plan[n]; ok {
			sum.Units = append(sum.Units, seam.UnitChanges{Unit: pathOf(n), Changes: changes})
			sum.Applies = append(sum.Applies, pathOf(n))
		} else {
			sum.Unchanged = append(sum.Unchanged, pathOf(n))
		}
	}
	return sum
}

// U3K9Asking is while u3k9's question waits, and U3K9Approved when Lee
// approves it with terrace approve (approve-*).
var (
	U3K9Asking   = At(12, 10, 0)
	U3K9Approved = At(12, 12, 0)
)

// U3K9 is u3k9, the agent's apply of acme-prod/production this morning:
// it changes two units, so needs only the click, which Lee gives with
// terrace approve at 12:12, and it's done in one round (one-round-*).
func U3K9() Run {
	s := &script{}
	run := K7F2Started()
	run.Code = "u3k9"
	s.at(At(12, 6, 0), run)
	plan := map[string][]seam.Change{
		"data/bucket": {update("aws_s3_bucket_lifecycle_configuration.raw", "rule")},
		"web/service": {update("aws_ecs_service.web", "desired_count")},
	}
	planEvery(s, k7f2Names(), At(12, 6, 1), k7f2Path, plan)
	sum := summed(k7f2Names(), k7f2Path, plan, At(12, 8, 0), seam.NeedClick)
	s.at(sum.PlannedAt, sum)
	s.at(sum.PlannedAt, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: sum.ExpiresAt})
	s.at(U3K9Approved, seam.Answered{
		Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaApprove,
	})
	s.at(U3K9Approved, seam.ApplyStarted{Round: 1})
	done := seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: time.Minute + 41*time.Second, Unchanged: sum.Unchanged}
	for _, u := range []timed{t("data/bucket", 9.6), mt("web/service", 1, 41)} {
		p := k7f2Path(u.unit)
		started := U3K9Approved.Add(500 * time.Millisecond)
		s.at(started, seam.UnitStarted{Unit: p, Phase: seam.PhaseApply, Round: 1})
		s.at(started.Add(u.took), seam.UnitApplied{Unit: p, Round: 1, Changes: plan[u.unit], Duration: u.took})
		done.Results = append(done.Results, seam.Result{Unit: p, Outcome: seam.OutcomeApplied, Round: 1, Applied: 1, Planned: 1})
		done.Totals = done.Totals.Plus(seam.Count(plan[u.unit]))
	}
	finished := U3K9Approved.Add(time.Minute + 42*time.Second)
	s.at(finished, seam.RoundFinished{Round: 1, Applied: []unit.Path{k7f2Path("data/bucket"), k7f2Path("web/service")}, Totals: done.Totals, Duration: done.Duration})
	done.Next = seam.Steps(run, seam.StepKindShow)
	s.at(finished, done)
	return s.run(map[int]time.Time{1: U3K9Approved})
}

// R6D9Asking is while r6d9's question waits (destroy-*).
var R6D9Asking = At(15, 7, 0)

// r6d9Destroys are what r6d9 destroys in each of staging's data units,
// named from its target, in the run's order.
var r6d9Destroys = []struct {
	unit  string
	addrs []string
}{
	{"bucket", []string{
		"aws_s3_bucket.raw", "aws_s3_bucket_policy.raw", "aws_s3_bucket_versioning.raw",
		"aws_s3_bucket_server_side_encryption_configuration.raw", "aws_s3_bucket_public_access_block.raw",
		"aws_s3_bucket_lifecycle_configuration.raw", "aws_s3_bucket_notification.raw",
	}},
	{"database", []string{
		"aws_db_instance.main", "aws_kms_key.db", "aws_secretsmanager_secret.db_password", "aws_db_subnet_group.main",
		"aws_db_parameter_group.pg16", "aws_security_group.db", "aws_vpc_security_group_ingress_rule.db_from_app",
		"aws_kms_alias.db", "aws_secretsmanager_secret_version.db_password", "aws_iam_role.rds_monitoring",
		"aws_iam_role_policy_attachment.rds_monitoring",
	}},
	{"stream", []string{
		"aws_kinesis_stream.events", "aws_kinesis_firehose_delivery_stream.events", "aws_iam_role.firehose",
		"aws_iam_role_policy.firehose", "aws_cloudwatch_log_group.firehose",
	}},
	{"etl", []string{
		"aws_glue_job.events", "aws_glue_trigger.hourly", "aws_iam_role.glue", "aws_iam_role_policy.glue",
		"aws_s3_object.etl_script",
	}},
}

// r6d9HoldsData are the resources r6d9 destroys that hold data.
var r6d9HoldsData = map[string]bool{
	"aws_s3_bucket.raw": true, "aws_db_instance.main": true, "aws_kms_key.db": true, "aws_secretsmanager_secret.db_password": true,
}

func r6d9Path(name string) unit.Path { return path("acme-staging/staging/data/" + region + "/" + name) }

// R6D9 is r6d9, the agent's destroy of acme-staging/staging/data: planned
// at 15:06, it needs the click and the sign-in, as any destroy in a human
// tier does. Its red flags are listed one by one, its amber destroys
// folded into one.
func R6D9() Run {
	s := &script{}
	plan := map[string][]seam.Change{}
	var names []string
	units := make([]seam.Unit, len(r6d9Destroys))
	for i, d := range r6d9Destroys {
		names = append(names, d.unit)
		units[i] = seam.Unit{Path: r6d9Path(d.unit), Name: d.unit}
		for _, a := range d.addrs {
			plan[d.unit] = append(plan[d.unit], destroy(a))
		}
	}
	s.at(At(15, 5, 0), seam.RunStarted{
		Code: "r6d9", Verb: config.VerbDestroy, Target: path("acme-staging/staging/data"), By: seam.ByAgent,
		Tier: "staging", Levels: seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelHuman},
		Units: units, Region: region, Count: len(units), Host: seam.Host{Name: "acme-mac", Boot: "boot-1"},
	})
	planEvery(s, names, At(15, 5, 1), r6d9Path, plan)
	sum := summed(names, r6d9Path, plan, At(15, 6, 0), seam.NeedClickAndSignin)
	amber := 0
	for _, d := range r6d9Destroys {
		for _, a := range d.addrs {
			if !r6d9HoldsData[a] {
				amber++
				continue
			}
			sum.Flags = append(sum.Flags, seam.Flag{Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: a, Unit: r6d9Path(d.unit), HoldsData: true})
		}
	}
	sum.Flags = append(sum.Flags, seam.Flag{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Count: amber})
	s.at(sum.PlannedAt, sum)
	s.at(sum.PlannedAt, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClickAndSignin, ExpiresAt: sum.ExpiresAt, SignIn: "acme-staging-delete"})
	return s.run(map[int]time.Time{1: R6D9Asking})
}

// B6M3 is b6m3, Lee's plan of acme-prod/production at 14:45, once k7f2 is
// done: nothing is left to change, so it prints no summary and asks
// nothing (plan-none-*).
func B6M3() Run {
	s := &script{}
	run := k7f2PlanStarted()
	run.Code = "b6m3"
	started := At(14, 45, 0)
	s.at(started, run)
	planEvery(s, k7f2Names(), started.Add(time.Second), k7f2Path, nil)
	done := started.Add(time.Minute + 47*time.Second)
	sum := summed(k7f2Names(), k7f2Path, nil, done, seam.NeedNone)
	sum.ExpiresAt = time.Time{}
	s.at(done, sum)
	s.at(done, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: done.Sub(started), Unchanged: sum.Unchanged})
	return s.run(nil)
}

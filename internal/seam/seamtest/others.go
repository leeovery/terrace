package seamtest

import (
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// P2G7Applying is 4m 31s into p2g7 (apply-free-*).
var P2G7Applying = At(14, 40, 31)

// p2g7's units, named from the folder every unit shares, as their
// dependencies sit outside the target (decision 32).
var p2g7Units = []string{"platform/vpc", "platform/cluster", "api/cache", "api/queue", "api/alb", "api/database", "api/service"}

func p2g7Path(name string) unit.Path { return path("acme-staging/staging/" + region + "/" + name) }

// P2G7 is p2g7, Lee's apply of acme-staging/staging/api with --with-deps,
// --local and --affected, in staging, whose tier lets an apply run with
// no approval: Terragrunt plans as it applies, and nothing asks. It runs
// to 4m 31s in, api/service still applying.
func P2G7() Run {
	s := &script{}
	started := At(14, 36, 0)
	units := make([]seam.Unit, len(p2g7Units))
	for i, n := range p2g7Units {
		units[i] = seam.Unit{Path: p2g7Path(n), Name: n}
	}
	s.at(started, seam.RunStarted{
		Code: "p2g7", Verb: config.VerbApply, Target: path("acme-staging/staging/api"),
		Flags: seam.Flags{WithDeps: true, Local: true, Affected: true}, By: seam.ByYou,
		Tier: "staging", Levels: seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelHuman},
		Units: units, Region: region, Count: len(units), Host: seam.Host{Name: "acme-mac", Boot: "boot-1"},
	})
	s.at(started, seam.ApplyStarted{Round: 1})
	at := started.Add(2 * time.Second)
	for _, n := range p2g7Units[:5] {
		p := p2g7Path(n)
		s.at(at, seam.UnitStarted{Unit: p, Phase: seam.PhaseApply, Round: 1})
		s.at(at.Add(20*time.Second), seam.UnitApplied{Unit: p, Round: 1, Duration: 20 * time.Second})
		at = at.Add(30 * time.Second)
	}
	db := p2g7Path("api/database")
	dbTook := 4*time.Minute + 12*time.Second
	s.at(started.Add(3*time.Second), seam.UnitStarted{Unit: db, Phase: seam.PhaseApply, Round: 1})
	s.at(started.Add(3*time.Second+dbTook), seam.UnitApplied{
		Unit: db, Round: 1, Changes: []seam.Change{update("aws_db_instance.main", "instance_class")}, Duration: dbTook,
	})
	svc := p2g7Path("api/service")
	s.at(At(14, 40, 12), seam.UnitStarted{Unit: svc, Phase: seam.PhaseApply, Round: 1})
	s.at(At(14, 40, 30), seam.UnitOutput{Unit: svc, Line: "aws_ecs_service.api: Modifying... " +
		"[id=arn:aws:ecs:eu-west-1:444455556666:service/acme-staging/api]"})
	s.at(P2G7Applying.Add(-time.Millisecond), seam.Progress{
		Phase: seam.PhaseApply, Round: 1, Done: 6, Total: 7, Running: 1, NoChanges: 5, Estimate: 20 * time.Second,
	})
	return s.run(nil)
}

// H3W8Asking is while h3w8's question waits (summary-click-*).
var H3W8Asking = At(11, 23, 0)

func h3w8Path(name string) unit.Path { return path("acme-shared/shared/" + region + "/" + name) }

// H3W8 is h3w8, the agent's apply of acme-shared/shared this morning: it
// needs only the click, moves a resource, removes one from state and
// leaves out a unit its exclude block names. Nobody approved it, and it
// expired at 12:21.
func H3W8() Run {
	s := &script{}
	started := At(11, 20, 0)
	names := []string{"dns/zones", "ecr/repos", "iam/sso", "network/transit", "logs/archive"}
	units := make([]seam.Unit, len(names))
	for i, n := range names {
		units[i] = seam.Unit{Path: h3w8Path(n), Name: n}
	}
	run := seam.RunStarted{
		Code: "h3w8", Verb: config.VerbApply, Target: path("acme-shared/shared"), By: seam.ByAgent,
		Tier: "shared", Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Units: units, Region: region, Count: len(units), Host: seam.Host{Name: "acme-mac", Boot: "boot-1"},
	}
	s.at(started, run)
	move := change(seam.ChangeKindMove, "aws_ssoadmin_permission_set.read_only")
	move.From = "aws_ssoadmin_permission_set.readonly"
	plan := map[string][]seam.Change{
		"ecr/repos":    {add("aws_ecr_repository.etl"), update("aws_ecr_lifecycle_policy.default", "policy")},
		"iam/sso":      {move, update("aws_ssoadmin_permission_set_inline_policy.read_only", "inline_policy")},
		"logs/archive": {change(seam.ChangeKindForget, "aws_s3_bucket.cloudtrail_2019")},
	}
	excluded := seam.UnitExcluded{Unit: h3w8Path("network/transit"), Reason: "its exclude block leaves it out"}
	s.at(started.Add(time.Second), excluded)
	at := started.Add(2 * time.Second)
	sum := seam.Summary{
		Round: 1, Rounds: 1, PlannedAt: At(11, 21, 0), ExpiresAt: At(12, 21, 0), Needs: seam.NeedClick,
		Flags: []seam.Flag{
			{Level: seam.FlagLevelNote, Kind: seam.FlagKindMove, Address: move.Address, From: move.From, Unit: h3w8Path("iam/sso")},
			{Level: seam.FlagLevelNote, Kind: seam.FlagKindForget, Address: "aws_s3_bucket.cloudtrail_2019", Unit: h3w8Path("logs/archive")},
		},
		Excluded: []seam.UnitExcluded{excluded},
	}
	for _, n := range names {
		if n == "network/transit" {
			continue
		}
		p := h3w8Path(n)
		s.at(at, seam.UnitStarted{Unit: p, Phase: seam.PhasePlan, Round: 1})
		s.at(at.Add(5*time.Second), seam.UnitPlanned{Unit: p, Round: 1, Changes: plan[n], Duration: 5 * time.Second})
		at = at.Add(6 * time.Second)
		if changes, ok := plan[n]; ok {
			sum.Units = append(sum.Units, seam.UnitChanges{Unit: p, Changes: changes})
		} else {
			sum.Unchanged = append(sum.Unchanged, p)
		}
	}
	s.at(sum.PlannedAt, sum)
	s.at(sum.PlannedAt, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: sum.ExpiresAt})
	s.at(sum.ExpiresAt, seam.Answered{Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerExpired})
	s.at(sum.ExpiresAt, seam.RunFinished{
		End: seam.StateExpired, Round: 1, Rounds: 1, Duration: time.Hour + time.Minute,
		Next: seam.Steps(run, seam.EndKinds(seam.StateExpired, config.VerbApply)...),
	})
	return s.run(map[int]time.Time{1: H3W8Asking})
}

// LongNamesRunning is 40s into l9n2, its long-named unit still applying.
var LongNamesRunning = At(15, 0, 40)

// longName is a unit name longer than any row has room for, beside its
// counts and time: 83 cells.
var longName = strings.Repeat("services/", 8) + "api-gateway"

// longNamesStarted is l9n2's start, as verb, over api/db and the long
// unit.
func longNamesStarted(s *script, verb config.Verb) (db, long unit.Path) {
	names := []string{"api/db", longName}
	units := make([]seam.Unit, len(names))
	for i, n := range names {
		units[i] = seam.Unit{Path: p2g7Path(n), Name: n}
	}
	s.at(At(15, 0, 0), seam.RunStarted{
		Code: "l9n2", Verb: verb, Target: path("acme-staging/staging/" + region), By: seam.ByYou,
		Tier: "staging", Levels: seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelHuman},
		Units: units, Region: region, Count: len(units), Host: seam.Host{Name: "acme-mac", Boot: "boot-1"},
	})
	return units[0].Path, units[1].Path
}

// longNamesApplying is l9n2's apply to 40s in: api/db applied with a
// change, the long unit applying, its output the latest line.
func longNamesApplying() (s *script, long unit.Path) {
	s = &script{}
	db, long := longNamesStarted(s, config.VerbApply)
	started := At(15, 0, 0)
	s.at(started, seam.ApplyStarted{Round: 1})
	s.at(started.Add(time.Second), seam.UnitStarted{Unit: db, Phase: seam.PhaseApply, Round: 1})
	s.at(started.Add(time.Second), seam.UnitStarted{Unit: long, Phase: seam.PhaseApply, Round: 1})
	s.at(started.Add(20*time.Second), seam.UnitApplied{
		Unit: db, Round: 1, Changes: []seam.Change{update("aws_db_instance.main", "instance_class")}, Duration: 19 * time.Second,
	})
	s.at(LongNamesRunning.Add(-time.Second), seam.UnitOutput{Unit: long, Line: "aws_api_gateway_rest_api.main: Modifying..."})
	s.at(LongNamesRunning.Add(-time.Millisecond), seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 1, Total: 2, Running: 1})
	return s, long
}

// LongNames is l9n2, an apply in staging of two units, one with a name
// longer than a row's room: the short one applied with a change, the long
// one applying, its output the latest line.
func LongNames() Run {
	s, _ := longNamesApplying()
	return s.run(nil)
}

// LongNamesApplied is l9n2 run on: the long unit applied with a change,
// and the run done.
func LongNamesApplied() Run {
	s, long := longNamesApplying()
	s.at(At(15, 0, 50), seam.UnitApplied{
		Unit: long, Round: 1, Changes: []seam.Change{update("aws_api_gateway_rest_api.main", "body")}, Duration: 49 * time.Second,
	})
	s.at(At(15, 0, 50), seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 50 * time.Second})
	return s.run(nil)
}

// LongNamesPlanned is l9n2 as a plan: api/db planned with a change, and
// the long unit planned against its mock outputs, waiting for round 2.
func LongNamesPlanned() Run {
	s := &script{}
	db, long := longNamesStarted(s, config.VerbPlan)
	at := At(15, 0, 1)
	s.at(at, seam.UnitStarted{Unit: db, Phase: seam.PhasePlan, Round: 1})
	s.at(at, seam.UnitStarted{Unit: long, Phase: seam.PhasePlan, Round: 1})
	s.at(at.Add(4*time.Second), seam.UnitPlanned{
		Unit: db, Round: 1, Changes: []seam.Change{update("aws_db_instance.main", "instance_class")}, Duration: 4 * time.Second,
	})
	s.at(at.Add(6*time.Second), seam.UnitPlanned{
		Unit: long, Round: 1, Changes: []seam.Change{update("aws_api_gateway_rest_api.main", "body")}, Duration: 6 * time.Second,
		Wait: &seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{db}},
	})
	return s.run(nil)
}

// LongNamesAsking is when l9n2's destroy draws its summary and asks.
var LongNamesAsking = At(15, 1, 0)

// LongNamesSummarised is l9n2 as a destroy, its summary up and its
// question asked: the long unit destroys a stage that holds data and api/db
// its instance, so the long name is in a flag, what's destroyed and the
// units list, and a unit as long is excluded.
func LongNamesSummarised() Run {
	s := &script{}
	db, long := longNamesStarted(s, config.VerbDestroy)
	at := At(15, 0, 1)
	s.at(at, seam.UnitStarted{Unit: db, Phase: seam.PhasePlan, Round: 1})
	s.at(at, seam.UnitStarted{Unit: long, Phase: seam.PhasePlan, Round: 1})
	dbGone, stageGone := destroy("aws_db_instance.main"), destroy("aws_api_gateway_stage.production_v1_legacy")
	s.at(at.Add(4*time.Second), seam.UnitPlanned{Unit: db, Round: 1, Changes: []seam.Change{dbGone}, Duration: 4 * time.Second})
	s.at(at.Add(6*time.Second), seam.UnitPlanned{Unit: long, Round: 1, Changes: []seam.Change{stageGone}, Duration: 6 * time.Second})
	planned := at.Add(6 * time.Second)
	sum := seam.Summary{
		Round: 1, Rounds: 1, PlannedAt: planned, ExpiresAt: planned.Add(time.Hour), Needs: seam.NeedClickAndSignin,
		Flags: []seam.Flag{
			{Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: stageGone.Address, Unit: long, HoldsData: true},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Address: dbGone.Address, Unit: db},
		},
		Units: []seam.UnitChanges{
			{Unit: db, Changes: []seam.Change{dbGone}},
			{Unit: long, Changes: []seam.Change{stageGone}},
		},
		Excluded: []seam.UnitExcluded{{Unit: p2g7Path(longName + "-legacy"), Reason: "exclude block"}},
	}
	s.at(planned, sum)
	s.at(planned, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClickAndSignin, ExpiresAt: sum.ExpiresAt, SignIn: "acme-staging-delete"})
	return s.run(map[int]time.Time{1: LongNamesAsking})
}

// ShortNamesRunning is 40s into s4n8, vpc quiet and db just written.
var ShortNamesRunning = At(15, 10, 40)

// ShortNames is s4n8, an apply in staging of four units with short names:
// vpc and db running, db's output the latest line, dns and kms queued.
func ShortNames() Run {
	s := &script{}
	started := At(15, 10, 0)
	names := []string{"vpc", "db", "dns", "kms"}
	units := make([]seam.Unit, len(names))
	for i, n := range names {
		units[i] = seam.Unit{Path: p2g7Path(n), Name: n}
	}
	s.at(started, seam.RunStarted{
		Code: "s4n8", Verb: config.VerbApply, Target: path("acme-staging/staging/" + region), By: seam.ByYou,
		Tier: "staging", Levels: seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelHuman},
		Units: units, Region: region, Count: len(units), Host: seam.Host{Name: "acme-mac", Boot: "boot-1"},
	})
	s.at(started, seam.ApplyStarted{Round: 1})
	for _, u := range units[:2] {
		s.at(started.Add(time.Second), seam.UnitStarted{Unit: u.Path, Phase: seam.PhaseApply, Round: 1})
	}
	s.at(ShortNamesRunning.Add(-time.Second), seam.UnitOutput{Unit: units[1].Path, Line: "aws_db_instance.main: Modifying..."})
	s.at(ShortNamesRunning.Add(-time.Millisecond), seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 0, Total: 4, Running: 2})
	return s.run(nil)
}

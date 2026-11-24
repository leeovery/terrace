package lists_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// over is a run of verb over u in tier.
func over(verb config.Verb, tier config.TierName, u unit.Path) seam.RunStarted {
	return seam.RunStarted{
		Verb: verb, Target: u, By: seam.ByAgent, Tier: tier,
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
		Units:  []seam.Unit{{Path: u, Name: u.Base()}}, Count: 1,
	}
}

// recorded starts, in the repo's records under r, the run ev starts, then
// appends events to it.
func recorded(t *testing.T, r record.Config, conf *config.Config, ev seam.RunStarted, events ...seam.Event) *record.Run {
	t.Helper()
	s, err := record.Open(r.For(identity, conf))
	if err != nil {
		t.Fatal(err)
	}
	run, lease, err := s.Start(t.Context(), ev, record.Facts{Root: root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	for _, ev := range events {
		if _, _, err := run.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	return run
}

// applied records, in the repo's records under r, an apply of u in tier
// production, approved and closed done, u applied.
func applied(t *testing.T, r record.Config, conf *config.Config, u unit.Path) seam.Code {
	t.Helper()
	expires := epoch.Add(time.Hour)
	run := recorded(t, r, conf, over(config.VerbApply, "production", u),
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: expires, Needs: seam.NeedClick,
			Units: []seam.UnitChanges{{Unit: u, Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "terraform_data.main"}}}}},
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: expires})
	if _, err := run.Approve(t.Context(), seam.Question{Round: 1, Seq: 1}, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []seam.Event{
		seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: u, Round: 1}, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1},
	} {
		if _, _, err := run.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	return run.Code()
}

// excludedBy records, in the repo's records under r, a plan of u whose
// summary says Terragrunt left it out by its exclude block.
func excludedBy(t *testing.T, r record.Config, conf *config.Config, u unit.Path) seam.Code {
	t.Helper()
	return recorded(t, r, conf, over(config.VerbPlan, config.DefaultTier, u),
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, Needs: seam.NeedNone, Excluded: []seam.UnitExcluded{{Unit: u, Reason: "exclude block"}}},
		seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1}).Code()
}

// 3.1.17, 3.4.14, 2.S9: ls lists each unit the survey found, a stack's
// generated unit among them, matched to a tier by its generated path alone,
// with what the kept runs say of it: its last apply, and Terragrunt's
// leaving it out, which no new find predicts.
func TestUnitsListsEachUnitWithItsTierAndHistory(t *testing.T) {
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: prod, stagingAPI: staging, stackWorker: staging},
		prodAPI, stagingAPI, stackWorker, toolsCI)}
	r := records(t, func() time.Time { return epoch })
	code := applied(t, r, s.survey.Config, prodAPI)
	excluding := excludedBy(t, r, s.survey.Config, toolsCI)

	s.survey.Target = unit.Root()
	listed, err := lister(s, &tg{}, nil, r).Units(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

	if err != nil {
		t.Fatalf("Units() error = %v", err)
	}
	if !listed.Target.IsRoot() || listed.RootName != "infra" {
		t.Errorf("Units() of %s in %q, want the root, as the survey found it, in infra, the identity's name", listed.Target, listed.RootName)
	}
	got := listed.Units
	want := []struct {
		path unit.Path
		tier config.TierName
	}{
		{prodAPI, "production"}, {stagingAPI, "staging"}, {stackWorker, "queue"}, {toolsCI, config.DefaultTier},
	}
	if len(got) != len(want) {
		t.Fatalf("Units() = %+v, want %d units", got, len(want))
	}
	for i, w := range want {
		if got[i].Path != w.path || got[i].Tier != w.tier {
			t.Errorf("Units()[%d] = %s in %s; want %s in %s", i, got[i].Path, got[i].Tier, w.path, w.tier)
		}
	}
	if a := got[0].LastApply; a == nil || a.Run != code || a.State != seam.StateDone {
		t.Errorf("api's last apply = %+v, want %s's, done", a, code)
	}
	if x := got[3].Excluded; x == nil || x.Run != excluding || x.Reason != "exclude block" || got[0].Excluded != nil {
		t.Errorf("tools/ci's exclusion = %+v, api's %+v; want tools/ci's by %s's exclude block, api's none", x, got[0].Excluded, excluding)
	}
}

// Each unit listed carries, for home, the folder of its account, none
// without one; what its tier needs of a person for each verb; and the
// units it reads outputs from, as Terragrunt's discovery found them.
func TestUnitsCarryTheirAccountLevelsAndTheUnitsTheyRead(t *testing.T) {
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: prod, stagingAPI: staging}, prodAPI, stagingAPI, toolsCI)}
	s.survey.Units[0].Dependencies = []unit.Path{stagingAPI}
	s.survey.Target = unit.Root()
	listed, err := lister(s, &tg{}, nil, records(t, func() time.Time { return epoch })).Units(t.Context(), start.SurveyInput{Cwd: root, Target: "."})
	if err != nil {
		t.Fatalf("Units() error = %v", err)
	}
	want := []struct {
		account unit.Path
		levels  seam.TierLevels
		needs   []unit.Path
	}{
		{prod.Dir, seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever}, []unit.Path{stagingAPI}},
		{staging.Dir, seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelHuman}, nil},
		{unit.Path{}, seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelAllow}, nil},
	}
	for i, w := range want {
		if got := listed.Units[i]; got.Account != w.account || got.Levels != w.levels || !slices.Equal(got.Needs, w.needs) {
			t.Errorf("Units()[%d] in %v needs %+v and reads %v; want %v, %+v and %v", i, got.Account, got.Levels, got.Needs, w.account, w.levels, w.needs)
		}
	}
}

// What a start's first checks refuse, ls refuses, reading no run: a
// *lists.RefusedError.
func TestUnitsRefusesWhatTheSurveyRefuses(t *testing.T) {
	refusal := &terragrunt.NoUnitsError{Target: prodAPI}

	_, err := lister(&surveyor{err: refusal}, &tg{}, nil, records(t, nil)).Units(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

	if _, ok := errors.AsType[*lists.RefusedError](err); !ok || !errors.Is(err, refusal) {
		t.Errorf("Units() = %v, want the refusal, a *lists.RefusedError", err)
	}
}

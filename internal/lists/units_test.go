package lists_test

import (
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// applied records, in the repo's records under r, an apply of u in tier
// production, approved and closed done, u applied.
func applied(t *testing.T, r record.Config, conf *config.Config, u unit.Path) seam.Code {
	t.Helper()
	s, err := record.Open(r.For(identity, conf))
	if err != nil {
		t.Fatal(err)
	}
	run, lease, err := s.Start(t.Context(), seam.RunStarted{
		Verb: config.VerbApply, Target: u, By: seam.ByAgent, Tier: "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
		Units:  []seam.Unit{{Path: u, Name: u.Base()}}, Count: 1,
	}, record.Facts{Root: root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	expires := epoch.Add(time.Hour)
	for _, ev := range []seam.Event{
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: expires, Needs: seam.NeedClick,
			Units: []seam.UnitChanges{{Unit: u, Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "terraform_data.main"}}}}},
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: expires},
	} {
		if _, _, err := run.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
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

// 3.1.17, 3.4.14, 2.S9: ls lists each unit the survey found, a stack's
// generated unit among them, with the tier its path takes, whether its
// exclude block leaves it out of a plan, and what the kept runs say of it.
func TestUnitsListsEachUnitWithItsTierAndHistory(t *testing.T) {
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: prod, stagingAPI: staging, stackWorker: staging},
		prodAPI, stagingAPI, stackWorker, toolsCI)}
	f := &tg{excluded: []unit.Path{toolsCI}}
	r := records(t, func() time.Time { return epoch })
	code := applied(t, r, s.survey.Config, prodAPI)

	got, err := lister(s, f, nil, r).Units(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

	if err != nil {
		t.Fatalf("Units() error = %v", err)
	}
	want := []struct {
		path     unit.Path
		tier     config.TierName
		excluded bool
	}{
		{prodAPI, "production", false}, {stagingAPI, "staging", false}, {stackWorker, "staging", false}, {toolsCI, config.DefaultTier, true},
	}
	if len(got) != len(want) {
		t.Fatalf("Units() = %+v, want %d units", got, len(want))
	}
	for i, w := range want {
		if got[i].Path != w.path || got[i].Tier != w.tier || got[i].Excluded != w.excluded {
			t.Errorf("Units()[%d] = %s in %s, excluded %t; want %s in %s, excluded %t",
				i, got[i].Path, got[i].Tier, got[i].Excluded, w.path, w.tier, w.excluded)
		}
	}
	if a := got[0].LastApply; a == nil || a.Run != code || a.State != seam.StateDone {
		t.Errorf("api's last apply = %+v, want %s's, done", a, code)
	}
	if ex := f.excludes; len(ex) != 1 || ex[0].Command != "plan" || ex[0].Profile != "" || len(ex[0].Units) != len(want) {
		t.Errorf("Units() asked for the excluded units with %+v, want a plan's of every unit, under no profile", ex)
	}
}

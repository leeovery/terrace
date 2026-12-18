package cli_test

import (
	"encoding/json/jsontext"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

var (
	service = path("acme-prod/production/api/service")
	alarms  = path("acme-prod/production/ops/alarms")
	cdn     = path("acme-prod/production/web/cdn")
)

// everyShape is a run of verb over every kind of unit a summary names: vpc
// and database changing, service unchanged, alarms failing to plan, and cdn
// excluded.
func everyShape(verb config.Verb) seam.RunStarted {
	ev := started(verb)
	ev.Units = []seam.Unit{
		{Path: vpc, Name: "platform/vpc"}, {Path: database, Name: "api/database"},
		{Path: service, Name: "api/service"}, {Path: alarms, Name: "ops/alarms"},
	}
	ev.Count = len(ev.Units)
	return ev
}

// fullSummary is a plan with each part a summary has: a red replace forced
// by an attribute of a resource that holds data, an amber destroy, a note
// for a unit planned against mock outputs, and an error flag with its
// diagnostic; a deletion of each kind, an unchanged unit and an excluded
// one.
// identityCenter is a profile of the AWS config called name, whose
// credentials come from the Identity Center profile signIn.
func identityCenter(name, signIn config.ProfileName) cloud.Profile {
	return cloud.Profile{Name: name, IdentityCenter: &cloud.IdentityCenter{
		Profile: signIn, Session: "acme", StartURL: "https://acme.awsapps.com/start", Region: "eu-west-1",
		AccountID: "111122223333", RoleName: "Apply",
	}}
}

// heldFor is a run whose approved click is held for profile's login.
func heldFor(t *testing.T, w *world, profile config.ProfileName) *record.Run {
	t.Helper()
	run := w.waiting(seam.NeedClick)
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	w.append(run, seam.ClickHeld{Question: q1, Profile: profile})
	return run
}

func fullSummary() seam.Summary {
	sum := seam.Summary{
		Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClickAndSignin,
		Units: []seam.UnitChanges{
			{Unit: vpc, Changes: []seam.Change{
				{Kind: seam.ChangeKindDestroy, Address: "aws_vpc_endpoint.s3"},
				{Kind: seam.ChangeKindAdd, Address: "aws_vpc_endpoint.dynamodb", Attributes: []seam.Attribute{
					{Name: "service_name", After: jsontext.Value(`"com.amazonaws.eu-west-1.dynamodb"`)},
				}},
			}},
			{Unit: database, Changes: []seam.Change{
				{Kind: seam.ChangeKindReplace, Address: "aws_db_instance.main", Why: "replace_because_cannot_update", Attributes: []seam.Attribute{
					{Name: "engine_version", Before: jsontext.Value(`"15.4"`), After: jsontext.Value(`"16.1"`), Why: seam.AttributeWhyForcesReplacement},
					{Name: "password", Sensitive: true},
				}},
			}},
		},
		Applies: []unit.Path{vpc, database},
		Flags: []seam.Flag{
			{Level: seam.FlagLevelRed, Kind: seam.FlagKindReplace, Address: "aws_db_instance.main", Unit: database,
				ForcedBy: []string{"engine_version"}, HoldsData: true},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Address: "aws_vpc_endpoint.s3", Unit: vpc},
			{Level: seam.FlagLevelNote, Kind: seam.FlagKindMocked, Unit: service,
				Mocks: &seam.Mocks{Units: []unit.Path{path("acme-shared/shared/platform/dns")}}},
			{Level: seam.FlagLevelError, Kind: seam.FlagKindError, Unit: alarms,
				Diagnostic: []string{"Error: Unsupported argument", "", "  on main.tf line 4, in resource \"aws_cloudwatch_metric_alarm\" \"cpu\":"}},
		},
		Unchanged: []unit.Path{service},
		Excluded:  []seam.UnitExcluded{{Unit: cdn, Reason: "exclude block in its terragrunt.hcl"}},
	}
	seam.SortFlags(sum.Flags)
	return sum
}

// 3.4.6 to 3.4.9, 3.4.12, 4.4.7, 4.6.6, 4.7: each shape a run takes, with
// every part it may hold, pinned by its golden.
func TestTheShapesOfARun(t *testing.T) {
	tests := []struct {
		name, golden string
		run          func(*testing.T, *world) *record.Run
	}{
		{"a summary with every part", "show-summary.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			sum := fullSummary()
			run := w.start(everyShape(config.VerbApply), sum,
				seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt},
				seam.NoteAttached{Text: "the database replacement is the upgrade"})
			return run
		}},
		{"a question whose delete sign-in isn't set up", "show-signin-unset.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			sum := fullSummary()
			return w.start(everyShape(config.VerbApply), sum,
				seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt, SignInMissing: true})
		}},
		{"a plan whose offer its tiers refuse", "show-offer-refused.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			ev := everyShape(config.VerbPlan)
			ev.OfferRefused = &seam.OfferRefused{Kind: errkind.KindNever, Tiers: []config.TierName{"production"}, Units: []unit.Path{vpc, database}}
			sum := fullSummary()
			sum.Needs = seam.NeedNone
			return w.start(ev, sum)
		}},
		{"a click held for its login", "show-held.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			w.cloud.SetProfile(identityCenter("acme-prod-apply", "acme-prod-apply"))
			return heldFor(t, w, "acme-prod-apply")
		}},
		{"a click held for a chained profile's login, its sign-in the chain's root", "show-held-chained.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			w.cloud.SetProfile(identityCenter("acme-prod-apply", "acme-prod"))
			return heldFor(t, w, "acme-prod-apply")
		}},
		{"a click held for a profile the AWS config doesn't have, no login", "show-held-unknown.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			return heldFor(t, w, "acme-prod-apply")
		}},
		{"approved, waiting for the delete sign-in", "show-signing-in.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			sum := fullSummary()
			sum.Needs = seam.NeedClickAndSignin
			run := w.start(everyShape(config.VerbApply), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt})
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			return run
		}},
		{"approved, expired before its apply began", "show-expired-approved.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			sum := fullSummary()
			sum.Needs = seam.NeedClick
			run := w.start(everyShape(config.VerbApply), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt})
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			w.clock.set(epoch.Add(2 * time.Hour))
			return run
		}},
		{"a close with units unchanged and left out", "show-closed.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			sum := fullSummary()
			sum.Needs = seam.NeedClick
			run := w.start(everyShape(config.VerbApply), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt})
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			w.append(run, seam.ApplyStarted{Round: 1}, seam.RoundFinished{Round: 1}, seam.RunFinished{
				End: seam.StateDone, Round: 1, Rounds: 1, Duration: 3 * time.Minute,
				Results: []seam.Result{
					{Unit: vpc, Outcome: seam.OutcomeApplied, Round: 1, Duration: time.Minute, Applied: 2, Planned: 2},
					{Unit: database, Outcome: seam.OutcomeApplied, Round: 1, Duration: 2 * time.Minute, Applied: 1, Planned: 1},
				},
				Unchanged: []unit.Path{service},
				Excluded:  []seam.UnitExcluded{{Unit: alarms, Reason: "--queue-exclude-dir"}},
				Next:      []seam.Step{{Kind: seam.StepKindShow, Command: "terrace show k7f2"}},
			})
			return run
		}},
		{"a plan whose offer was taken, failed", "show-taken-failed.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			sum := fullSummary()
			sum.Needs = seam.NeedClick
			run := w.start(everyShape(config.VerbPlan), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt})
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			w.append(run, seam.ApplyStarted{Round: 1}, seam.RunFinished{
				End: seam.StateFailed, Round: 1, Rounds: 1, StoppedWhile: seam.StateApplying,
				Results: []seam.Result{{Unit: vpc, Outcome: seam.OutcomeUnknown, Round: 1, Planned: 2, Why: seam.UnknownWhyKilled}},
				Next: []seam.Step{
					{Kind: seam.StepKindLog, Command: "terrace show k7f2 --log"},
					{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"},
				},
			})
			return run
		}},
		{"a failed plan, saying what it has no plan of", "show-plan-failed.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			sum := seam.Summary{
				Round: 1, Rounds: 1, PlannedAt: epoch, Needs: seam.NeedNone,
				Units: []seam.UnitChanges{{Unit: vpc, Changes: []seam.Change{{Kind: seam.ChangeKindAdd, Address: "aws_vpc_endpoint.dynamodb"}}}},
				Flags: []seam.Flag{{Level: seam.FlagLevelError, Kind: seam.FlagKindError, Unit: database,
					Diagnostic: []string{"Error: Unsupported argument"}}},
				Unchanged:  []unit.Path{alarms},
				NotPlanned: []seam.UnitNotPlanned{{Unit: database}, {Unit: service, Needs: database}},
			}
			return w.start(everyShape(config.VerbPlan), sum, seam.RunFinished{
				End: seam.StateFailed, Round: 1, Rounds: 1, Unchanged: []unit.Path{alarms},
				Next: []seam.Step{
					{Kind: seam.StepKindLog, Command: "terrace show k7f2 --log"},
					{Kind: seam.StepKindAgain, Command: "terrace plan acme-prod/production"},
				},
			})
		}},
		{"a run whose process stopped, saying why", "show-crashed.json", func(t *testing.T, w *world) *record.Run {
			t.Helper()
			run, lease, err := w.store.Start(t.Context(), started(config.VerbApply), record.Facts{Root: root}, nil)
			if err != nil {
				t.Fatal(err)
			}
			said, err := run.StderrFile()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := said.WriteString("panic: runtime error: index out of range [3] with length 3\n\ngoroutine 1 [running]:\nmain.main()\n"); err != nil {
				t.Fatal(err)
			}
			if err := said.Close(); err != nil {
				t.Fatal(err)
			}
			if err := lease.Close(); err != nil {
				t.Fatal(err)
			}
			return run
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			run := tt.run(t, w)

			code, stdout, stderr := w.terrace("show", string(run.Code()), "--json")

			if code != 0 || stderr != "" {
				t.Errorf("terrace show --json = %d, %q; want 0", code, stderr)
			}
			golden(t, tt.golden, stdout)
		})
	}
}

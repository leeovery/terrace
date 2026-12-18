package engine_test

import (
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// 4.3.2, 5.1.3, decision 49: a destroy in a tier that asks plans with
// -destroy for its summary, needs the click and the sign-in, and once
// approved runs Terragrunt's own destroy from that plan's folder, its plan
// JSON there until then, in one round that Terragrunt orders.
func TestADestroyThatAsksRunsTerragruntsDestroyFromItsPlan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbDestroy, []terragrunt.Unit{tgUnit(database), tgUnit(service, database)}, signInSetUp)
		w.tg.QueuePlan(terragrunttest.Run{
			Plans: plans{
				database: planJSON(t, []resourceChange{destroy("aws_db_instance.main")}, "endpoint"),
				service:  planJSON(t, []resourceChange{destroy("aws_ecs_service.api")}),
			},
			Results: succeeded(database, service),
		})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(service, database)})
		done := w.start()
		settle(time.Second)
		planned := w.tg.Planned()
		if len(planned) != 1 || !planned[0].Destroy {
			t.Fatalf("planned %+v, want one plan with -destroy", planned)
		}
		if st := w.state(); st.Needs != seam.NeedClickAndSignin || len(events[seam.UnitPlanned](w)[1:2]) != 1 || events[seam.UnitPlanned](w)[1].Wait != nil {
			t.Fatalf("the destroy's question needs %s, want the click and sign-in, and no unit waiting", st.Needs)
		}
		if got := w.state().Summary.Applies; !slices.Equal(got, []unit.Path{database, service}) {
			t.Errorf("the destroy's summary applies %v, want every unit it destroys", got)
		}
		json := terragrunt.SavedPlanOf(terragrunt.PlanDir(planned[0].Dir), database).JSON
		if _, err := os.Stat(json); err != nil {
			t.Fatalf("the destroy's plan JSON before its destroy: %v, want it kept for the destroy's guard", err)
		}

		w.approve()
		w.signIn()
		close := w.finish(done)

		applied := w.tg.Applied()
		if len(applied) != 1 || applied[0].Verb != config.VerbDestroy || applied[0].Plans != terragrunt.PlanDir(planned[0].Dir) ||
			!slices.Equal(unitsOf(applied[0].Units), []unit.Path{database, service}) {
			t.Fatalf("applied %+v, want one destroy of both units from the plan's folder", applied)
		}
		if close.End != seam.StateDone || close.Rounds != 1 || w.roundsLeft() {
			t.Errorf("the close = %s of %d rounds, plan files kept: %t, want done in one round, files gone", close.End, close.Rounds, w.roundsLeft())
		}
	})
}

// Decision 49, 7.5.2: a destroy keeps the plan JSON of the units it
// destroys from, for its destroy, and deletes that of the units it doesn't,
// as soon as it knows them: it holds secrets in plain text.
func TestADestroyDeletesThePlanJSONOfTheUnitsItDoesntDestroy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbDestroy, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
		w.tg.QueuePlan(terragrunttest.Run{
			Plans:   plans{database: planJSON(t, []resourceChange{destroy("aws_db_instance.main")}), cache: unchangedPlan(t)},
			Results: succeeded(database, cache),
		})
		done := w.start()
		settle(time.Second)

		dir := terragrunt.PlanDir(w.tg.Planned()[0].Dir)
		for u, kept := range map[unit.Path]bool{database: true, cache: false} {
			if _, err := os.Stat(terragrunt.SavedPlanOf(dir, u).JSON); (err == nil) != kept {
				t.Errorf("%s's plan JSON at the question: %v, want kept: %t", u, err, kept)
			}
		}
		cancelRun(t, w)
		w.finish(done)
	})
}

// 5.1.3: any destroy in a tier that names a delete sign-in needs the click
// and the sign-in, even one whose plan deletes no resource, as a unit
// holding only outputs.
func TestADestroyNeedsTheSignInThoughItDeletesNoResource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbDestroy, []terragrunt.Unit{tgUnit(database)}, signInNamed)
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, nil, "endpoint")}, Results: succeeded(database)})
		done := w.start()
		settle(time.Second)

		if st := w.state(); st.State != seam.StateWaiting || st.Needs != seam.NeedClickAndSignin {
			t.Errorf("the destroy is %s needing %s, want waiting for the click and sign-in", st.State, st.Needs)
		}
		cancelRun(t, w)
		w.finish(done)
	})
}

// 4.3.3, decision 49: a destroy in a tier that allows it runs Terragrunt's
// destroy alone, with no plan phase and no question.
func TestADestroyInATierThatAllowsItRunsWithNoPlan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbDestroy, []terragrunt.Unit{tgUnit(database)}, allowed)
		w.tg.QueueApply(terragrunttest.Run{
			Events:  []terragrunt.Event{tofuSaid(database, "destroy", "Destroy complete! Resources: 2 destroyed.")},
			Results: succeeded(database),
		})

		close := w.finish(w.start())

		applied := w.tg.Applied()
		if len(w.tg.Planned()) != 0 || len(applied) != 1 || applied[0].Verb != config.VerbDestroy || applied[0].Plans != "" {
			t.Fatalf("planned %d times and applied %+v, want one destroy with no plan", len(w.tg.Planned()), applied)
		}
		if close.End != seam.StateDone || close.Totals != (seam.Totals{Destroy: 2}) || len(events[seam.ApprovalWaiting](w)) != 0 {
			t.Errorf("the close = %s, totals %+v, want done, two destroyed, no question", close.End, close.Totals)
		}
	})
}

// Decision 49: Terragrunt's destroy plans again, so a unit destroyed
// destroyed what OpenTofu's own lines say, not what its reviewed plan held.
func TestADestroyCountsWhatOpenTofuSaysItDestroyed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbDestroy, []terragrunt.Unit{tgUnit(database)}, signInSetUp)
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{destroy("aws_db_instance.main")})}, Results: succeeded(database)})
		w.tg.QueueApply(terragrunttest.Run{
			Events: []terragrunt.Event{
				tofuSaid(database, "destroy", "aws_db_instance.main: Destruction complete after 3s"),
				tofuSaid(database, "destroy", "aws_db_subnet_group.main: Destruction complete after 1s"),
				tofuSaid(database, "destroy", "Destroy complete! Resources: 2 destroyed."),
			},
			Results: succeeded(database),
		})
		done := w.start()
		settle(time.Second)
		w.approve()
		w.signIn()

		close := w.finish(done)

		if r := resultFor(t, close, database); close.Totals != (seam.Totals{Destroy: 2}) || r.Applied != 2 || len(events[seam.UnitApplied](w)[0].Changes) != 2 {
			t.Errorf("the close's totals = %+v, api/database %+v, want both resources OpenTofu destroyed counted", close.Totals, r)
		}
	})
}

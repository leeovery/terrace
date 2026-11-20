package engine_test

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// The accounts of the tests' guard: the one the units expect, which the
// apply profile reaches, and another.
const (
	prodAccount  account.ID = "111122223333"
	otherAccount account.ID = "444455556666"
)

// guarded is a run whose units expect the acme-prod account, as the guard
// file above them names it.
func guarded(_ *seam.RunStarted, spec *engine.Spec) {
	spec.Accounts = map[unit.Path]account.Account{}
	for _, u := range spec.Units {
		spec.Accounts[u.Path] = account.Account{Name: "acme-prod", Dir: path("acme-prod"), File: path("acme-prod"), ID: prodAccount}
	}
}

// reachOther has the apply profile's credentials reach another account
// than its units expect.
func (w *world) reachOther() {
	w.cloud.SetIdentity(cloud.Identity{Credentials: cloud.ProfileCredentials(applyProfile), Account: otherAccount})
}

// heldBack fails t unless Run's error is the guard's, naming u, and the run
// closed failed with nothing applied since its round planned, u held back
// with the mismatch, both accounts and the profile.
func heldBack(t *testing.T, w *world, err error, u unit.Path, appliedBefore int) {
	t.Helper()
	if mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err); !ok || mismatch.Unit != u {
		t.Errorf("Run() error = %v, want the guard's mismatch naming %s", err, u)
	}
	st := w.state()
	if st.Finished == nil || st.Finished.End != seam.StateFailed || len(w.tg.Applied()) != appliedBefore {
		t.Fatalf("the run is %s after %d applies, want closed failed with %d", st.State, len(w.tg.Applied()), appliedBefore)
	}
	want := &seam.AccountMismatch{Expected: prodAccount, Found: otherAccount, Profile: applyProfile}
	if r := resultFor(t, *st.Finished, u); r.Outcome != seam.OutcomeNotReached || r.Unreached != seam.StateFailed || !reflect.DeepEqual(r.Mismatch, want) {
		t.Errorf("%s's result = %+v, want not reached, held back by %+v", u, r, want)
	}
}

// 2.5.3: just before each round applies, the apply's credentials must
// reach the account its units expect, whatever kind of round it is:
// otherwise nothing applies, and the run closes failed naming the unit,
// both accounts and the profile.
func TestTheAccountGuardHoldsBackAnApplyToAnotherAccount(t *testing.T) {
	changes := []resourceChange{modify("aws_db_instance.main")}
	tests := []struct {
		name string
		verb config.Verb
		opts []option
		live func(*testing.T, *world) error
	}{
		{
			name: "an asked apply",
			verb: config.VerbApply,
			live: func(t *testing.T, w *world) error {
				t.Helper()
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, changes)}, Results: succeeded(database)})
				done := w.start()
				settle(time.Second)
				w.reachOther()
				w.approve()
				return <-done
			},
		},
		{
			name: "a plan's offer taken",
			verb: config.VerbPlan,
			live: func(t *testing.T, w *world) error {
				t.Helper()
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, changes)}, Results: succeeded(database)})
				done := w.start()
				settle(time.Second)
				w.reachOther()
				w.approve()
				return <-done
			},
		},
		{
			name: "an apply with no plan phase",
			verb: config.VerbApply,
			opts: []option{allowed},
			live: func(_ *testing.T, w *world) error {
				w.reachOther()
				return <-w.start()
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, tt.verb, []terragrunt.Unit{tgUnit(database)}, append(tt.opts, guarded)...)

				err := tt.live(t, w)

				heldBack(t, w, err, database, 0)
			})
		})
	}
}

// 2.5.3: credentials can change between rounds: a later round is checked
// as the first was, and what applied before stays applied.
func TestTheAccountGuardChecksEveryRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)}, guarded)
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(etl, stream)},
			Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
			Results: succeeded(stream, etl),
		})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(stream)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})}, Results: succeeded(etl)})
		done := w.start()
		settle(time.Second)
		w.approve()
		settle(time.Second)
		w.reachOther()
		w.approve()

		heldBack(t, w, <-done, etl, 1)
		if r := resultFor(t, *w.state().Finished, stream); r.Outcome != seam.OutcomeApplied {
			t.Errorf("data/stream's result = %+v, want applied in round 1", r)
		}
	})
}

// 2.5.3, 2.5.4: credentials that reach the expected account apply; a unit
// with no account, as with no guard, isn't checked, and a round with none
// to check asks the cloud nothing. A tier that names no apply profile is
// checked with the environment's own credentials (6.1.3).
func TestTheAccountGuardLetsAnApplyToTheExpectedAccount(t *testing.T) {
	unitOutside := func(_ *seam.RunStarted, spec *engine.Spec) {
		spec.Accounts = map[unit.Path]account.Account{outside: {Name: "acme-shared", Dir: path("acme-shared"), ID: prodAccount}}
	}
	noApplyProfile := func(_ *seam.RunStarted, spec *engine.Spec) {
		spec.Policy.Profiles = map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod-read"}
	}
	profile, environment := cloud.ProfileCredentials(applyProfile), cloud.EnvironmentCredentials()
	tests := []struct {
		name       string
		opts       []option
		other      bool
		asked      cloud.Credentials
		wantChecks int
	}{
		{"the expected account", []option{guarded}, false, profile, 1},
		{"the environment's credentials", []option{guarded, noApplyProfile}, true, environment, 1},
		{"no guard", nil, true, profile, 0},
		{"no account for the units it applies", []option{unitOutside}, true, profile, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, append(tt.opts, allowed)...)
				w.cloud.SetIdentity(cloud.Identity{Credentials: environment, Account: prodAccount})
				if tt.other {
					w.reachOther()
				}
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})

				close := w.finish(w.start())

				if close.End != seam.StateDone || len(w.tg.Applied()) != 1 {
					t.Errorf("the close = %s after %d applies, want done after one", close.End, len(w.tg.Applied()))
				}
				if got := w.cloud.IdentityCalls(tt.asked); got != tt.wantChecks {
					t.Errorf("the cloud was asked of %s %d times, want %d", tt.asked, got, tt.wantChecks)
				}
			})
		})
	}
}

// 2.5.3: credentials that can't say whose they are, the cloud out of
// reach, apply to no account the guard can't check: the run closes failed
// with the cloud's error, nothing applied.
func TestTheAccountGuardAppliesNothingItCantCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed, guarded)
		w.cloud.OutOfReach(cloud.ProfileCredentials(applyProfile))

		err := <-w.start()

		if _, ok := errors.AsType[*cloud.AccountMismatchError](err); ok || err == nil {
			t.Errorf("Run() error = %v, want the cloud's", err)
		}
		st := w.state()
		if st.Finished == nil || st.Finished.End != seam.StateFailed || len(w.tg.Applied()) != 0 {
			t.Fatalf("the run is %s after %d applies, want closed failed with none", st.State, len(w.tg.Applied()))
		}
		if r := resultFor(t, *st.Finished, database); r.Outcome != seam.OutcomeNotReached || r.Mismatch != nil {
			t.Errorf("api/database's result = %+v, want not reached, with no mismatch", r)
		}
	})
}

// 6.1.3, 6.2.1: a plan's offer taken records the credentials its apply runs
// with, which its start didn't know, before its tools start, so a process
// killed mid-apply leaves them recorded: the apply profile and the names of
// what its clean environment removes, cleaned as the Terragrunt client
// cleans it. An offer not taken records none, nor does one cancelled before
// its apply starts.
func TestAPlansOfferTakenRecordsItsApplysCredentials(t *testing.T) {
	environ := []string{"AWS_PROFILE=acme-staging", "TG_PARALLELISM=8", "HOME=/home/acme"}
	removed := terragrunt.CleanEnvironment(environ, applyProfile).Removed
	if len(removed) == 0 {
		t.Fatal("the clean environment removes nothing from the test's environment: the test checks nothing")
	}
	tests := []struct {
		name      string
		taken     bool
		cancelled bool
		want      []record.PhaseFacts
	}{
		{"taken", true, false, []record.PhaseFacts{{Phase: config.PhaseApply, Profile: applyProfile, Unset: removed}}},
		{"not taken", false, false, nil},
		{"taken, cancelled before its apply starts", true, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(database)})
				w.engine.Environ = environ
				if tt.cancelled {
					w.engine.Logins = cancellingLogins{w}
				}
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
				hold := make(chan struct{})
				w.tg.QueueApply(terragrunttest.Run{Hold: hold, Results: succeeded(database)})
				done := w.start()
				settle(time.Second)

				if tt.taken {
					w.approve()
				}
				settle(time.Second)

				facts, err := w.run.Facts()
				if err != nil || !reflect.DeepEqual(facts.Phases, tt.want) {
					t.Errorf("the run's phases as it applies = %+v, %v, want %+v", facts.Phases, err, tt.want)
				}
				close(hold)
				if err := <-done; err != nil {
					t.Errorf("Run() error = %v", err)
				}
			})
		})
	}
}

// 6.1.3, 6.3.3: an apply phase added once the run is approved, a plan's
// offer taken or a destroy that asks, records what the start's login check
// found of the environment's own credentials, where both run with them.
func TestAnAddedApplyPhaseCarriesTheStartsEmptyEnvironment(t *testing.T) {
	changes := map[config.Verb]resourceChange{
		config.VerbPlan:    modify("aws_db_instance.main"),
		config.VerbDestroy: destroy("aws_db_instance.main"),
	}
	for verb, change := range changes {
		for _, empty := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, the environment empty %t", verb, empty), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					started := record.Facts{Phases: []record.PhaseFacts{{Phase: config.PhasePlan, EnvironmentEmpty: empty}}}
					w := newWorldOf(t, verb, []terragrunt.Unit{tgUnit(database)}, started, withTheEnvironmentsCredentials, signInSetUp)
					w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{change})}, Results: succeeded(database)})
					w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
					done := w.start()
					settle(time.Second)
					w.approve()
					if verb == config.VerbDestroy {
						if _, err := w.run.SignIn(t.Context(), "acme-prod-delete"); err != nil {
							t.Fatal(err)
						}
					}
					w.finish(done)

					facts, err := w.run.Facts()
					want := append(started.Phases, record.PhaseFacts{Phase: config.PhaseApply, EnvironmentEmpty: empty})
					if err != nil || !reflect.DeepEqual(facts.Phases, want) {
						t.Errorf("the run's phases once applied = %+v, %v, want %+v", facts.Phases, err, want)
					}
				})
			})
		}
	}
}

// withTheEnvironmentsCredentials is a run whose phases all run with the
// environment's own credentials, which hold nothing the clean environment
// removes.
func withTheEnvironmentsCredentials(_ *seam.RunStarted, spec *engine.Spec) {
	spec.Policy.Profiles, spec.Apply.Profiles = nil, nil
}

// A plan whose offer the apply's tiers refuse, its apply policy the zero
// one, asks nothing and applies nothing: it closes done once planned.
func TestAPlanWhoseOfferIsRefusedAsksNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(database)}, func(_ *seam.RunStarted, spec *engine.Spec) {
			spec.Apply = config.Policy{}
		})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})

		close := w.finish(w.start())

		summary := w.state().Summary
		if close.End != seam.StateDone || len(events[seam.ApprovalWaiting](w)) != 0 || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s, asked %d times, applied %d, want done with neither", close.End, len(events[seam.ApprovalWaiting](w)), len(w.tg.Applied()))
		}
		if summary.Needs != seam.NeedNone || !summary.ExpiresAt.IsZero() || len(summary.Units) != 1 {
			t.Errorf("the summary needs %s, expires at %v, of %d units, want the plan's changes, needing nothing and never expiring", summary.Needs, summary.ExpiresAt, len(summary.Units))
		}
	})
}

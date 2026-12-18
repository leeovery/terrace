package engine_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
)

// waitingWorld is a world whose apply of api/database, which changes one
// resource, waits for the click once started: changes of its plan, where
// given, in place of the one.
func waitingWorld(t *testing.T, opts ...option) (*world, <-chan error) {
	t.Helper()
	return waitingWorldOf(t, []resourceChange{modify("aws_db_instance.main")}, opts...)
}

// signOut has profile's Identity Center sign-in expire, which signing in
// again mends.
func (w *world) signOut(profile config.ProfileName) {
	w.cloud.SetProfile(cloud.Profile{Name: profile, IdentityCenter: &cloud.IdentityCenter{
		Profile: profile, StartURL: "https://acme.awsapps.com/start", Region: "eu-west-2", AccountID: "111122223333", RoleName: "AdministratorAccess",
	}})
	w.cloud.SignOut(cloud.ProfileCredentials(profile))
}

func waitingWorldOf(t *testing.T, changes []resourceChange, opts ...option) (*world, <-chan error) {
	t.Helper()
	w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, opts...)
	w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, changes)}, Results: succeeded(database)})
	w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
	done := w.start()
	settle(time.Second)
	return w, done
}

// 4.S8, 4.4.3, 4.4.4, 4.5.9: a run waiting for the click that no one
// answers for its plan's hour expires, by the wall clock, recorded on the
// run; its plan files go, and next is the run again.
func TestAnUnansweredQuestionExpiresWithItsPlan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		st := w.state()
		expiresAt := st.ExpiresAt
		if !st.Summary.PlannedAt.Equal(st.StartedAt) || !expiresAt.Equal(st.StartedAt.Add(time.Hour)) {
			t.Errorf("planned at %v, expiring at %v, want planned as it started at %v, expiring the tier's hour on", st.Summary.PlannedAt, expiresAt, st.StartedAt)
		}

		close := w.finish(done)

		answers := w.state().Answers
		if len(answers) != 1 || answers[0].Answered.Answer != seam.AnswerExpired || !answers[0].At.Equal(expiresAt) {
			t.Errorf("the answers = %+v, want one expiry at %v", answers, expiresAt)
		}
		if close.End != seam.StateExpired || len(w.tg.Applied()) != 0 || w.roundsLeft() {
			t.Errorf("the close = %s after %d applies, plan files kept: %t, want expired, nothing applied, files gone", close.End, len(w.tg.Applied()), w.roundsLeft())
		}
		want := []seam.Step{{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"}}
		if !reflect.DeepEqual(close.Next, want) {
			t.Errorf("next = %+v, want %+v", close.Next, want)
		}
	})
}

// 4.6.6: where the run's process stops, its context ending, Run returns
// ctx's error and leaves the run unclosed: the record closes it as failed
// once the process has gone.
func TestARunWhoseProcessStopsIsLeftForTheRecordToClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
		ctx, stop := context.WithCancel(t.Context())
		done := w.startIn(ctx)
		settle(time.Second)

		stop()
		err := <-done

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v, want ctx's", err)
		}
		if st := w.state(); st.Finished != nil || st.State != seam.StateWaiting {
			t.Errorf("the run is %s, closed: %t, want still waiting, unclosed", st.State, st.Finished != nil)
		}
	})
}

// 4.S15, 4.8.3: a cancel while the run waits ends it at once, cancelled.
func TestACancelWhileWaitingEndsTheRunAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		cancelRun(t, w)
		close := w.finish(done)

		if close.End != seam.StateCancelled || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want cancelled, nothing applied", close.End, len(w.tg.Applied()))
		}
		if !w.state().EndedAt.Before(w.state().StartedAt.Add(time.Minute)) {
			t.Errorf("the run ended at %v, want at once", w.state().EndedAt)
		}
	})
}

// 5.2.4, decision 37: a person's no closes the run rejected, never cancelled.
func TestARejectClosesTheRunRejected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		if _, err := w.run.Reject(t.Context(), w.state().Question, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		close := w.finish(done)

		want := []seam.Step{{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"}}
		if close.End != seam.StateRejected || len(w.tg.Applied()) != 0 || !reflect.DeepEqual(close.Next, want) {
			t.Errorf("the close = %s, next %+v, after %d applies, want rejected, the run again, nothing applied", close.End, close.Next, len(w.tg.Applied()))
		}
	})
}

// 4.S21, 4.4.7: where the apply profile's login has expired by the time the
// click lands, nothing applies: the click is held, naming the profile,
// until the login works again, then the apply starts.
func TestAClickIsHeldWhileTheApplyProfilesLoginHasExpired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		creds := cloud.ProfileCredentials(applyProfile)
		w.signOut(applyProfile)
		q := w.state().Question
		w.approve()
		settle(time.Minute)

		st := w.state()
		if st.Held == nil || *st.Held != (seam.ClickHeld{Question: q, Profile: applyProfile}) || len(w.tg.Applied()) != 0 {
			t.Fatalf("the run with the login expired is %s, holding %+v, after %d applies, want the click held for %s, nothing applied", st.State, st.Held, len(w.tg.Applied()), applyProfile)
		}
		checks := w.cloud.IdentityCalls(creds)
		w.cloud.SetIdentity(cloud.Identity{Credentials: creds, Account: "111122223333"})
		close := w.finish(done)

		if checks < 4 || checks > 6 {
			t.Errorf("the login was checked %d times in a minute held, want about every 15s", checks)
		}
		if close.End != seam.StateDone || len(w.tg.Applied()) != 1 {
			t.Errorf("the close = %s after %d applies, want done once the login was fixed", close.End, len(w.tg.Applied()))
		}
		if got := w.types(); slices.Index(got, seam.TypeClickHeld) > slices.Index(got, seam.TypeApplyStarted) {
			t.Errorf("the run's steps = %v, want the click held before the apply started", got)
		}
	})
}

// 4.4.7: only a login the cloud says signing in mends holds the click:
// credentials signing in can't mend fail the run, naming the profile, with
// nothing applied.
func TestCredentialsSigningInCantMendFailTheRun(t *testing.T) {
	const gone config.ProfileName = "acme-prod-gone"
	tests := []struct {
		name    string
		profile config.ProfileName
		arrange func(*world)
	}{
		{"a sign-in no login command mends, as static keys refused", applyProfile, func(w *world) {
			w.cloud.SignOut(cloud.ProfileCredentials(applyProfile))
		}},
		{"a profile the AWS config lacks", gone, func(*world) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, done := waitingWorld(t, func(_ *seam.RunStarted, spec *engine.Spec) {
					spec.Policy.Profiles = map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod-read", config.PhaseApply: tt.profile}
				})
				tt.arrange(w)
				w.approve()

				err := <-done

				if signedOut, ok := errors.AsType[*cloud.SignedOutError](err); !ok || signedOut.Credentials != cloud.ProfileCredentials(tt.profile) {
					t.Errorf("Run() error = %v, want the cloud's, naming %s", err, tt.profile)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != seam.StateFailed || len(events[seam.ClickHeld](w)) != 0 || len(w.tg.Applied()) != 0 {
					t.Errorf("the run is %s, its click held %d times, after %d applies, want closed failed, nothing held or applied",
						st.State, len(events[seam.ClickHeld](w)), len(w.tg.Applied()))
				}
			})
		})
	}
}

// 4.4.7: a cloud out of reach holds nothing back, and the apply says what
// it meets.
func TestACloudOutOfReachHoldsNoClick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		w.cloud.OutOfReach(cloud.ProfileCredentials(applyProfile))
		w.approve()
		close := w.finish(done)

		if len(events[seam.ClickHeld](w)) != 0 || len(w.tg.Applied()) != 1 || close.End != seam.StateDone {
			t.Errorf("the run held its click: %t, applied %d times, closing %s, want no hold, one apply, done",
				len(events[seam.ClickHeld](w)) != 0, len(w.tg.Applied()), close.End)
		}
	})
}

// 4.4.7: a click held until its plan expires closes the run expired.
func TestAHeldClickExpiresWithItsPlan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		w.signOut(applyProfile)
		w.approve()
		close := w.finish(done)

		if close.End != seam.StateExpired || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want expired, nothing applied", close.End, len(w.tg.Applied()))
		}
	})
}

// 4.4.7: a click is held for any profile a tier can name, as config takes
// it.
func TestAClickIsHeldForAnyProfileATierCanName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const profile config.ProfileName = "admin@acme-prod"
		w, done := waitingWorld(t, func(_ *seam.RunStarted, spec *engine.Spec) {
			spec.Policy.Profiles = map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod-read", config.PhaseApply: profile}
		})
		w.signOut(profile)
		w.approve()
		settle(time.Minute)

		if st := w.state(); st.Held == nil || st.Held.Profile != profile {
			t.Errorf("the run is %s, holding %+v, want the click held for %s", st.State, st.Held, profile)
		}
		cancelRun(t, w)
		w.finish(done)
	})
}

// slowLogins answers as the world's cloud does, but its slow'th answer, from
// 1, takes two hours, past any test plan's expiry.
type slowLogins struct {
	cloud *cloudtest.Fake
	slow  int
	calls int
}

func (s *slowLogins) Identity(ctx context.Context, c cloud.Credentials) (cloud.Identity, error) {
	s.calls++
	if s.calls == s.slow {
		time.Sleep(2 * time.Hour)
	}
	return s.cloud.Identity(ctx, c)
}

// 4.4.3, 4.4.7: a plan that expires between its click and its apply, as the
// login's check or the account guard is slow to answer, applies nothing:
// the run closes expired, its apply never begun.
func TestAPlanExpiringBeforeItsApplyBeginsAppliesNothing(t *testing.T) {
	tests := []struct {
		name string
		opts []option
		slow int
	}{
		{"the login's check slow", nil, 1},
		{"the guard slow", []option{guarded}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, tt.opts...)
				w.engine.Logins = &slowLogins{cloud: w.cloud, slow: tt.slow}
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
				done := w.start()
				settle(time.Second)
				w.approve()

				close := w.finish(done)

				if close.End != seam.StateExpired || len(w.tg.Applied()) != 0 || len(events[seam.ApplyStarted](w)) != 0 {
					t.Errorf("the close = %s after %d applies, %d begun, want expired with none", close.End, len(w.tg.Applied()), len(events[seam.ApplyStarted](w)))
				}
			})
		})
	}
}

// 2.4.3: a plan's expiry runs from its start, so a slow plan doesn't
// lengthen its own life.
func TestAPlansExpiryRunsFromItsStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		hold := make(chan struct{})
		w.tg.QueuePlan(terragrunttest.Run{Hold: hold, Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
		done := w.start()
		settle(10 * time.Minute)
		close(hold)
		settle(time.Second)

		st := w.state()
		if !st.Summary.PlannedAt.Equal(st.StartedAt) || !st.ExpiresAt.Equal(st.StartedAt.Add(time.Hour)) {
			t.Errorf("planned at %v, expiring at %v, want planned as it started at %v, expiring the tier's hour on", st.Summary.PlannedAt, st.ExpiresAt, st.StartedAt)
		}
		cancelRun(t, w)
		w.finish(done)
	})
}

// 4.4.5, 4.4.8: an answer to a question that has passed lands on nothing:
// the run expired, and the late click approves nothing and applies nothing.
func TestALateAnswerToAPassedQuestionApprovesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		q := w.state().Question
		w.finish(done)

		_, err := w.run.Approve(t.Context(), q, seam.ByYou, seam.ViaApprove)

		if _, ok := errors.AsType[*record.NotWaitingError](err); !ok {
			t.Errorf("Approve(%+v) after the expiry error = %v, want a *NotWaitingError", q, err)
		}
		if len(w.tg.Applied()) != 0 || w.state().State != seam.StateExpired {
			t.Errorf("the run is %s after %d applies, want expired with nothing applied", w.state().State, len(w.tg.Applied()))
		}
	})
}

// 5.1.3, 5.5: a plan that deletes or replaces needs the click and the
// delete sign-in: the click lands, then the round waits for a sign-in,
// applying nothing until one lands.
func TestADeleteWaitsForTheSignInAfterItsClick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorldOf(t, []resourceChange{replace("aws_db_instance.main")}, signInSetUp)
		if st := w.state(); st.Needs != seam.NeedClickAndSignin {
			t.Fatalf("the replacement's question needs %s, want the click and sign-in", st.Needs)
		}
		w.approve()
		settle(time.Minute)
		if st := w.state(); st.State != seam.StateSigningIn || len(w.tg.Applied()) != 0 {
			t.Fatalf("the run once clicked is %s after %d applies, want signing in, nothing applied", st.State, len(w.tg.Applied()))
		}

		w.signIn()
		close := w.finish(done)

		if close.End != seam.StateDone || len(w.tg.Applied()) != 1 {
			t.Errorf("the close = %s after %d applies, want done once signed in", close.End, len(w.tg.Applied()))
		}
	})
}

// 5.1.3: in a tier that names no delete sign-in, a plan that deletes or
// replaces, or a destroy, takes the click alone, as any change does: it
// asks for the click, and once that lands, applies.
func TestADeleteWithNoSignInNamedTakesTheClickAlone(t *testing.T) {
	tests := []struct {
		name    string
		verb    config.Verb
		changes []resourceChange
	}{
		{"a delete", config.VerbApply, []resourceChange{destroy("aws_db_instance.main")}},
		{"a replace", config.VerbApply, []resourceChange{replace("aws_db_instance.main")}},
		{"a destroy", config.VerbDestroy, []resourceChange{destroy("aws_db_instance.main")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, tt.verb, []terragrunt.Unit{tgUnit(database)})
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, tt.changes)}, Results: succeeded(database)})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
				done := w.start()
				settle(time.Second)
				if st := w.state(); st.Needs != seam.NeedClick || st.Summary.Needs != seam.NeedClick {
					t.Fatalf("the question needs %s, its plan %s, want the click alone", st.Needs, st.Summary.Needs)
				}

				w.approve()
				close := w.finish(done)

				if close.End != seam.StateDone || len(w.tg.Applied()) != 1 {
					t.Errorf("the close = %s after %d applies, want done on the click alone", close.End, len(w.tg.Applied()))
				}
			})
		})
	}
}

// 5.1.3, 6.1.1, 2.5.3: a destroy a person approves, in a tier that names
// no delete sign-in, runs under the apply profile with no keys of a
// sign-in, the account guard checking that profile's credentials first.
func TestAnApprovedDestroyWithNoSignInNamedRunsUnderTheApplyProfile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbDestroy, []terragrunt.Unit{tgUnit(database)}, guarded)
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{destroy("aws_db_instance.main")})}, Results: succeeded(database)})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
		done := w.start()
		settle(time.Second)
		w.approve()
		w.finish(done)

		applied := w.tg.Applied()
		if len(applied) != 1 || applied[0].Verb != config.VerbDestroy || applied[0].Profile != applyProfile || applied[0].Keyed != nil {
			t.Fatalf("applied %+v, want one destroy under profile %s, with no sign-in's keys", applied, applyProfile)
		}
		if w.cloud.IdentityCalls(cloud.ProfileCredentials(applyProfile)) == 0 {
			t.Errorf("nothing asked of %s's credentials before the destroy, want its login and the guard checked", applyProfile)
		}
	})
}

// 5.1.6: a tier that names a delete sign-in its AWS config hasn't set up
// still asks for it, and says it isn't set up: its click is refused, never
// taken as the approval alone, and the run waits until its plan expires,
// applying nothing.
func TestADeleteWhoseNamedSignInIsntSetUpIsNeverApproved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorldOf(t, []resourceChange{destroy("aws_db_instance.main")}, signInNamed)
		var asked seam.ApprovalWaiting
		for _, e := range w.entries() {
			if q, ok := e.Event.(seam.ApprovalWaiting); ok {
				asked = q
			}
		}
		if asked.Needs != seam.NeedClickAndSignin || asked.SignIn != deleteSignIn.Profile || !asked.SignInMissing {
			t.Fatalf("the question = %+v, want the click and sign-in to %s, not set up", asked, deleteSignIn.Profile)
		}

		_, err := w.run.Approve(t.Context(), w.state().Question, seam.ByYou, seam.ViaTerminal)
		if _, ok := errors.AsType[*record.SignInMissingError](err); !ok {
			t.Fatalf("Approve() error = %v, want a *SignInMissingError", err)
		}
		close := w.finish(done)

		if close.End != seam.StateExpired || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want expired, nothing applied", close.End, len(w.tg.Applied()))
		}
	})
}

// 5.1.6: a question says its sign-in isn't set up only where it asks for
// one its tier names that isn't: not where the sign-in is set up, nor
// where the tier names none, nor where it needs the click alone.
func TestAQuestionSaysWhereItsSignInIsntSetUp(t *testing.T) {
	tests := []struct {
		name    string
		changes []resourceChange
		opts    []option
		want    bool
	}{
		{"a delete whose named sign-in isn't set up", []resourceChange{destroy("aws_db_instance.main")}, []option{signInNamed}, true},
		{"a delete with its sign-in set up", []resourceChange{destroy("aws_db_instance.main")}, []option{signInSetUp}, false},
		{"a delete with no sign-in named", []resourceChange{destroy("aws_db_instance.main")}, nil, false},
		{"a change alone", []resourceChange{modify("aws_db_instance.main")}, []option{signInNamed}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, done := waitingWorldOf(t, tt.changes, tt.opts...)
				if got := w.state().SignInMissing; got != tt.want {
					t.Errorf("the question's sign-in missing = %t, want %t", got, tt.want)
				}
				w.finish(done)
			})
		})
	}
}

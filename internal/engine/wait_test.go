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
	"github.com/leeovery/terrace/internal/config"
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
		w.cloud.SignOut(creds)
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

// 4.4.7: only a login the cloud says has expired holds the click: a cloud
// out of reach holds nothing back, and the apply says what it meets.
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
		w.cloud.SignOut(cloud.ProfileCredentials(applyProfile))
		w.approve()
		close := w.finish(done)

		if close.End != seam.StateExpired || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want expired, nothing applied", close.End, len(w.tg.Applied()))
		}
	})
}

// 4.4.5, 4.4.8: an answer to a question that has passed lands on nothing:
// the run expired, and the late click approves nothing and applies nothing.
func TestALateAnswerToAPassedQuestionApprovesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		q := w.state().Question
		w.finish(done)

		_, err := w.run.Approve(t.Context(), q, seam.ByYou, seam.ViaPrompt)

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

		if _, err := w.run.SignIn(t.Context(), "acme-prod-delete"); err != nil {
			t.Fatal(err)
		}
		close := w.finish(done)

		if close.End != seam.StateDone || len(w.tg.Applied()) != 1 {
			t.Errorf("the close = %s after %d applies, want done once signed in", close.End, len(w.tg.Applied()))
		}
	})
}

// 5.1.6: where the delete sign-in isn't set up, no sign-in approves the
// round: it waits until its plan expires.
func TestARoundWithNoSignInSetUpIsNeverApproved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorldOf(t, []resourceChange{destroy("aws_db_instance.main")})
		w.approve()
		settle(time.Second)
		if _, err := w.run.SignIn(t.Context(), "acme-prod-delete"); err != nil {
			t.Fatal(err)
		}
		close := w.finish(done)

		if close.End != seam.StateExpired || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want expired, nothing applied", close.End, len(w.tg.Applied()))
		}
	})
}

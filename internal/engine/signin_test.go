package engine_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/handoff"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
)

// signingIn is a run of database, a replacement, in a tier whose delete
// sign-in is set up, clicked and waiting for its sign-in.
func signingIn(t *testing.T) (*world, <-chan error) {
	t.Helper()
	w, done := waitingWorldOf(t, []resourceChange{replace("aws_db_instance.main")}, signInSetUp)
	w.approve()
	settle(time.Second)
	if st := w.state(); st.State != seam.StateSigningIn {
		t.Fatalf("the run once clicked is %s, want signing in", st.State)
	}
	return w, done
}

// 5.1.3, 5.5.2: a round that needs the delete sign-in never applies on its
// click alone: a sign-in the record says landed, with no keys the run took,
// applies nothing, and fails the run.
func TestAClickAndSignInRoundNeverAppliesOnTheClickAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)

		if _, err := w.run.SignIn(t.Context(), "acme-prod-delete"); err != nil {
			t.Fatal(err)
		}
		close := w.finishGiving(done, engine.ErrNoSignInKeys)

		if close.End != seam.StateFailed || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want failed, nothing applied", close.End, len(w.tg.Applied()))
		}
	})
}

// 5.5.8, 6.1.1: the run listens in a folder of its own once its click
// lands, takes the delete sign-in's keys, records the sign-in itself, and
// applies with them in the apply profile's place: the account guard checks
// them, and the record names the sign-in's profile for the phase.
func TestTheDeleteSignInsKeysApplyTheRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)
		keys := w.signIn()
		close := w.finish(done)

		applied := w.tg.Applied()
		if close.End != seam.StateDone || len(applied) != 1 || applied[0].Keys == nil || *applied[0].Keys != keys {
			t.Fatalf("the close = %s after %v, want done, applied with the sign-in's keys", close.End, applied)
		}
		if signedIn := events[seam.SignedIn](w); !reflect.DeepEqual(signedIn, []seam.SignedIn{{User: "acme-prod-delete"}}) {
			t.Errorf("the sign-ins recorded = %+v, want the delete sign-in's profile's, once", signedIn)
		}
		if dirs := w.door.dirs; !slices.Equal(dirs, []string{handoff.Folder(w.run.Dir())}) {
			t.Errorf("the run listened in %v, want its own folder's sign-in folder, once", dirs)
		}
		facts, err := w.run.Facts()
		if err != nil || !slices.ContainsFunc(facts.Phases, func(p record.PhaseFacts) bool {
			return p.Phase == config.PhaseDeleteSignin && p.Profile == "acme-prod-delete"
		}) {
			t.Errorf("the run's phases = %+v, %v, want the delete sign-in's", facts.Phases, err)
		}
	})
}

// 2.5.3, 6.1.1: the account guard checks the sign-in's keys before the
// round applies, as it checks a profile's: a delete sign-in whose profile
// reaches another account than the units expect applies nothing, though
// its keys are its own.
func TestTheAccountGuardChecksTheSignInsKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		elsewhere := func(_ *seam.RunStarted, spec *engine.Spec) {
			spec.DeleteSignIn = deleteSignIn
			spec.DeleteSignIn.Account = otherAccount
		}
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, elsewhere, guarded)
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{replace("aws_db_instance.main")})}, Results: succeeded(database)})
		done := w.start()
		settle(time.Second)
		w.approve()
		if err := w.give(w.deleteKeys(time.Hour, cloud.Identity{Account: otherAccount, PermissionSet: deleteSignIn.PermissionSet})); err != nil {
			t.Fatal(err)
		}
		err := <-done

		if mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err); !ok || mismatch.Found != otherAccount {
			t.Errorf("Run() error = %v, want the guard's mismatch, the keys in %s", err, otherAccount)
		}
		st := w.state()
		if st.Finished == nil || st.Finished.End != seam.StateFailed || len(w.tg.Applied()) != 0 {
			t.Fatalf("the run is %s after %d applies, want closed failed, nothing applied", st.State, len(w.tg.Applied()))
		}
		want := &seam.AccountMismatch{Expected: prodAccount, Found: otherAccount, Profile: "acme-prod-delete"}
		if r := resultFor(t, *st.Finished, database); !reflect.DeepEqual(r.Mismatch, want) {
			t.Errorf("database's mismatch = %+v, want %+v, under the sign-in's profile", r.Mismatch, want)
		}
	})
}

// 5.5.2: keys that don't act as the delete sign-in profile's permission
// set in its account, or that AWS won't say whose they are, are refused,
// saying why, and leave the run waiting for the sign-in.
func TestKeysOfAnotherAccountOrRoleAreRefused(t *testing.T) {
	tests := []struct {
		name string
		id   cloud.Identity
		why  handoff.Refusal
	}{
		{"another account's", cloud.Identity{Account: "444455556666", PermissionSet: "DeleteAccess"}, handoff.RefusedAccount},
		{"another permission set's", cloud.Identity{Account: "111122223333", PermissionSet: "ReadOnly"}, handoff.RefusedRole},
		{"a role of no permission set", cloud.Identity{Account: "111122223333"}, handoff.RefusedRole},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, done := signingIn(t)

				err := w.give(w.deleteKeys(time.Hour, tt.id))

				if refused, ok := errors.AsType[*handoff.RefusedError](err); !ok || refused.Why != tt.why {
					t.Errorf("give() error = %v, want refused for %s", err, tt.why)
				}
				if st := w.state(); st.State != seam.StateSigningIn || len(w.tg.Applied()) != 0 {
					t.Errorf("the run is %s after %d applies, want still signing in", st.State, len(w.tg.Applied()))
				}
				w.signIn()
				if close := w.finish(done); close.End != seam.StateDone {
					t.Errorf("the close once signed in = %s, want done", close.End)
				}
			})
		})
	}
}

// Keys whose owner the cloud can't say are refused, unchecked.
func TestKeysTheCloudCantPlaceAreRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)
		keys := w.deleteKeys(time.Hour, cloud.Identity{})
		w.cloud.SignOut(cloud.KeyCredentials(keys))

		err := w.give(keys)

		if _, ok := errors.AsType[*cloud.SignedOutError](err); !ok {
			t.Errorf("give() error = %v, want the cloud's", err)
		}
		if st := w.state(); st.State != seam.StateSigningIn {
			t.Errorf("the run is %s, want still signing in", st.State)
		}
		if _, err := w.run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		w.finish(done)
	})
}

// 5.5.2: nothing of the keys lands on disk: not the run's folder, its
// record, its facts or its log.
func TestTheSignInsKeysNeverLandOnDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)
		keys := w.signIn()
		w.finish(done)

		id, secret, token := keys.Reveal()
		err := filepath.WalkDir(w.stateDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, part := range []string{id, secret, token} {
				if strings.Contains(string(data), part) {
					t.Errorf("%s holds the keys' %s", path, part)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// 4.5.8: while the sign-in's keys last, a later round that deletes asks
// for the click alone, and applies with them; once they've expired, as
// round 1's apply took two minutes, it asks for the sign-in again, and
// applies with the new keys.
func TestALaterRoundThatDeletesAsksForTheSignInOnlyOnceItsKeysExpire(t *testing.T) {
	tests := []struct {
		name  string
		lasts time.Duration
		asks  seam.Need
	}{
		{"while the keys last", 2 * time.Hour, seam.NeedClick},
		{"once they've expired", time.Minute, seam.NeedClickAndSignin},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				applying := make(chan struct{})
				w := twoDeletingRounds(t, applying)
				done := w.start()
				settle(time.Second)
				w.approve()
				first := w.deleteKeys(tt.lasts, cloud.Identity{})
				if err := w.give(first); err != nil {
					t.Fatal(err)
				}
				settle(2 * time.Minute)
				close(applying)
				settle(time.Second)
				second := w.state()
				w.approve()
				if tt.asks == seam.NeedClickAndSignin {
					w.signIn()
				}
				end := w.finish(done)

				if second.Question.Round != 2 || second.Needs != tt.asks || second.Summary.Needs != seam.NeedClickAndSignin {
					t.Errorf("round %d asks for %s, its plan needing %s; want round 2 asking for %s", second.Question.Round, second.Needs, second.Summary.Needs, tt.asks)
				}
				applied := w.tg.Applied()
				if end.End != seam.StateDone || len(applied) != 2 || applied[1].Keys == nil {
					t.Fatalf("the close = %s after %v, want done, both rounds applied with keys", end.End, applied)
				}
				if reused := *applied[1].Keys == first; reused != (tt.asks == seam.NeedClick) {
					t.Errorf("round 2 applied with round 1's keys: %t, want %t", reused, tt.asks == seam.NeedClick)
				}
			})
		})
	}
}

// 4.5.8: keys that lapse between a later round's question and its click
// apply nothing: the round fails rather than apply with keys gone.
func TestKeysThatLapseBeforeALaterClickApplyNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := twoDeletingRounds(t, nil)
		done := w.start()
		settle(time.Second)
		w.approve()
		if err := w.give(w.deleteKeys(10*time.Minute, cloud.Identity{})); err != nil {
			t.Fatal(err)
		}
		settle(time.Minute)
		if st := w.state(); st.Question.Round != 2 || st.Needs != seam.NeedClick {
			t.Fatalf("the run asks %+v for %s, want round 2 for the click", st.Question, st.Needs)
		}
		settle(10 * time.Minute)
		w.approve()
		close := w.finishGiving(done, engine.ErrNoSignInKeys)

		if close.End != seam.StateFailed || len(w.tg.Applied()) != 1 {
			t.Errorf("the close = %s after %d applies, want failed, round 2 unapplied", close.End, len(w.tg.Applied()))
		}
	})
}

// A cancel while the run waits for the sign-in ends it at once (4.8.3),
// and the run listens no more.
func TestACancelWhileSigningInEndsTheRunAndItsListening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)

		if _, err := w.run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		close := w.finish(done)

		if close.End != seam.StateCancelled || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want cancelled, nothing applied", close.End, len(w.tg.Applied()))
		}
		if err := w.give(w.deleteKeys(time.Hour, cloud.Identity{})); !errors.Is(err, errNotListening) {
			t.Errorf("give() once closed = %v, want the run no longer listening", err)
		}
	})
}

// twoDeletingRounds is a run of data/stream and data/etl, each replacing
// a resource, data/etl planned against data/stream's mock outputs, so
// each round's plan needs the delete sign-in. Round 1's apply goes on until
// applying closes, where it's set.
func twoDeletingRounds(t *testing.T, applying <-chan struct{}) *world {
	t.Helper()
	w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)}, signInSetUp)
	w.tg.QueuePlan(terragrunttest.Run{
		Events:  []terragrunt.Event{mockRead(etl, stream)},
		Plans:   plans{stream: planJSON(t, []resourceChange{replace("aws_kinesis_stream.events")}, "stream_arn"), etl: planJSON(t, []resourceChange{replace("aws_glue_job.etl")})},
		Results: succeeded(stream, etl),
	})
	w.tg.QueueApply(terragrunttest.Run{Results: succeeded(stream), Hold: applying})
	w.tg.QueuePlan(terragrunttest.Run{Plans: plans{etl: planJSON(t, []resourceChange{replace("aws_glue_job.etl")})}, Results: succeeded(etl)})
	w.tg.QueueApply(terragrunttest.Run{Results: succeeded(etl)})
	return w
}

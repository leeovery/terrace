package engine_test

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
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
		want := terragrunt.Keyed{Keys: keys, Region: deleteSignIn.Region}
		if close.End != seam.StateDone || len(applied) != 1 || applied[0].Keyed == nil || *applied[0].Keyed != want {
			t.Fatalf("the close = %s after %v, want done, applied with the sign-in's keys in its region", close.End, applied)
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
		elsewhere := func(ev *seam.RunStarted, spec *engine.Spec) {
			signInSetUp(ev, spec)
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

		if refused, ok := errors.AsType[*handoff.RefusedError](err); !ok || refused.Why != handoff.RefusedUnchecked {
			t.Errorf("give() error = %v, want refused as unchecked", err)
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

// 4.5.8: every round that deletes asks for the click and a sign-in of its
// own: round 2 asks for both though round 1's keys still last, its door
// takes a new set, and it applies with that set, never round 1's.
func TestEachRoundThatDeletesAsksForASignInOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := twoDeletingRounds(t, nil, signInSetUp)
		done := w.start()
		settle(time.Second)
		w.approve()
		if err := w.give(w.deleteKeys(2*time.Hour, cloud.Identity{})); err != nil {
			t.Fatal(err)
		}
		settle(time.Second)
		w.approve()
		keys := w.otherKeys(2 * time.Hour)
		if err := w.give(keys); err != nil {
			t.Fatalf("round 2's door refused a new set of keys: %v", err)
		}
		end := w.finish(done)

		want := seam.ApprovalWaiting{Round: 2, Needs: seam.NeedClickAndSignin, SignIn: deleteSignIn.Profile}
		if asked := events[seam.ApprovalWaiting](w); len(asked) != 2 || asked[1].Round != want.Round || asked[1].Needs != want.Needs || asked[1].SignIn != want.SignIn {
			t.Errorf("the questions put = %+v, want round 2's asking for the click and the sign-in, as %+v", asked, want)
		}
		applied := w.tg.Applied()
		if end.End != seam.StateDone || len(applied) != 2 || applied[1].Keyed == nil || applied[1].Keyed.Keys != keys {
			t.Errorf("the close = %s after %v, want done, round 2 applied with its own keys", end.End, applied)
		}
	})
}

// 4.5.8, 5.1.6: with no delete sign-in named, a later round that deletes
// asks for the click alone, as round 1 did, and applies on it.
func TestALaterRoundThatDeletesWithNoSignInNamedTakesTheClickAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := twoDeletingRounds(t, nil)
		done := w.start()
		settle(time.Second)
		w.approve()
		settle(time.Second)
		w.approve()
		end := w.finish(done)

		asked := events[seam.ApprovalWaiting](w)
		if len(asked) != 2 || asked[1].Round != 2 || asked[1].Needs != seam.NeedClick || asked[1].SignInMissing {
			t.Errorf("the questions put = %+v, want round 2's asking for the click alone", asked)
		}
		if end.End != seam.StateDone || len(w.tg.Applied()) != 2 {
			t.Errorf("the close = %s after %d applies, want done, both rounds applied", end.End, len(w.tg.Applied()))
		}
	})
}

// 4.5.8: a round's keys go once its apply ends: round 2's sign-in landing
// on the record with no keys taken for it applies nothing, though round
// 1's keys would still last.
func TestARoundsKeysGoOnceItsApplyEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := twoDeletingRounds(t, nil, signInSetUp)
		done := w.start()
		settle(time.Second)
		w.approve()
		if err := w.give(w.deleteKeys(2*time.Hour, cloud.Identity{})); err != nil {
			t.Fatal(err)
		}
		settle(time.Second)
		w.approve()
		if _, err := w.run.SignIn(t.Context(), string(deleteSignIn.Profile)); err != nil {
			t.Fatal(err)
		}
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
// each round's plan deletes, in a world with opts. Round 1's apply goes on
// until applying closes, where it's set.
func twoDeletingRounds(t *testing.T, applying <-chan struct{}, opts ...option) *world {
	t.Helper()
	w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)}, opts...)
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

// 5.5.2: keys that have stopped working are refused before the cloud is
// asked of them or anything is recorded, and the run waits on for the
// sign-in.
func TestKeysThatHaveStoppedWorkingAreRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)

		err := w.give(w.deleteKeys(-time.Second, cloud.Identity{}))

		if refused, ok := errors.AsType[*handoff.RefusedError](err); !ok || refused.Why != handoff.RefusedExpired {
			t.Errorf("give() error = %v, want refused as expired", err)
		}
		if st := w.state(); st.State != seam.StateSigningIn || len(events[seam.SignedIn](w)) != 0 {
			t.Errorf("the run is %s, its sign-ins %v; want still signing in, none recorded", st.State, events[seam.SignedIn](w))
		}
		w.signIn()
		if close := w.finish(done); close.End != seam.StateDone {
			t.Errorf("the close once signed in = %s, want done", close.End)
		}
	})
}

// twoQueued is a handoff that, once given two sets of keys, has both taken
// back to back, as the real listener does for two peers in its backlog: two
// views whose sign-ins finished together.
type twoQueued struct {
	given  chan [2]cloud.Keys
	errs   chan [2]error
	closed chan struct{}
	once   sync.Once
}

func (h *twoQueued) Serve(ctx context.Context, take func(context.Context, cloud.Keys) error) error {
	select {
	case ks := <-h.given:
		h.errs <- [2]error{take(ctx, ks[0]), take(ctx, ks[1])}
	case <-ctx.Done():
	}
	<-h.closed
	return nil
}

func (h *twoQueued) Close() error {
	h.once.Do(func() { close(h.closed) })
	return nil
}

// 5.5.5: once a set of keys is taken, a second, as good, is refused as the
// run no longer waiting for it, and the run applies with the first: the
// second never takes the first's place, nor lets it go.
func TestTheFirstKeysTakenAreTheOnesTheRunAppliesWith(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, signInSetUp)
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{replace("aws_db_instance.main")})}, Results: succeeded(database)})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
		h := &twoQueued{given: make(chan [2]cloud.Keys), errs: make(chan [2]error, 1), closed: make(chan struct{})}
		w.engine.Listen = func(string) (engine.Handoff, error) { return h, nil }
		done := w.start()
		settle(time.Second)
		w.approve()
		settle(time.Second)
		first := w.deleteKeys(time.Hour, cloud.Identity{})
		second := w.otherKeys(time.Hour)

		h.given <- [2]cloud.Keys{first, second}
		errs := <-h.errs
		close := w.finish(done)

		if refused, ok := errors.AsType[*handoff.RefusedError](errs[1]); errs[0] != nil || !ok || refused.Why != handoff.RefusedNotWaiting {
			t.Errorf("the takes = %v / %v, want the first taken, the second refused as not waiting", errs[0], errs[1])
		}
		applied := w.tg.Applied()
		if close.End != seam.StateDone || len(applied) != 1 || applied[0].Keyed == nil || applied[0].Keyed.Keys != first {
			t.Errorf("the close = %s after %v, want done, applied with the first keys", close.End, applied)
		}
		if n := w.cloud.IdentityCalls(cloud.KeyCredentials(second)); n != 0 {
			t.Errorf("the cloud was asked of the second keys %d times, want never", n)
		}
	})
}

// A record that fails as the sign-in lands refuses the keys with a
// refusal of its own, holds nothing, and leaves the run waiting for the
// sign-in; the failure is the run's to give, once it closes.
func TestARecordThatFailsAsTheSignInLandsRefusesTheKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)
		events := filepath.Join(w.run.Dir(), "events.jsonl")
		if err := os.Chmod(events, 0o400); err != nil {
			t.Fatal(err)
		}

		err := w.give(w.deleteKeys(time.Hour, cloud.Identity{}))
		if err := os.Chmod(events, 0o600); err != nil {
			t.Fatal(err)
		}

		if refused, ok := errors.AsType[*handoff.RefusedError](err); !ok || refused.Why != handoff.RefusedUnrecorded {
			t.Errorf("give() error = %v, want refused as unrecorded", err)
		}
		if st := w.state(); st.State != seam.StateSigningIn {
			t.Errorf("the run is %s, want still signing in", st.State)
		}
		w.signIn()
		runErr := <-done
		if !errors.Is(runErr, fs.ErrPermission) {
			t.Errorf("Run() error = %v, want the record's failure as the sign-in landed", runErr)
		}
		if st := w.state(); st.Finished == nil || st.Finished.End != seam.StateDone {
			t.Errorf("the run is %s, want closed done once signed in", st.State)
		}
	})
}

// 5.5.2: keys refused as unrecorded are never held: a sign-in the record
// lands after them applies nothing.
func TestKeysWhoseSignInWentUnrecordedApplyNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)
		events := filepath.Join(w.run.Dir(), "events.jsonl")
		if err := os.Chmod(events, 0o400); err != nil {
			t.Fatal(err)
		}
		err := w.give(w.deleteKeys(time.Hour, cloud.Identity{}))
		if err := os.Chmod(events, 0o600); err != nil {
			t.Fatal(err)
		}
		if refused, ok := errors.AsType[*handoff.RefusedError](err); !ok || refused.Why != handoff.RefusedUnrecorded {
			t.Fatalf("give() error = %v, want refused as unrecorded", err)
		}

		if _, err := w.run.SignIn(t.Context(), string(deleteSignIn.Profile)); err != nil {
			t.Fatal(err)
		}
		close := w.finishGiving(done, engine.ErrNoSignInKeys)

		if close.End != seam.StateFailed || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want failed, nothing applied", close.End, len(w.tg.Applied()))
		}
	})
}

// hangingKeys answers as the world's cloud does for profiles, but for keys
// says it was asked, then hangs until its context ends: AWS hanging as the
// run checks the sign-in's keys.
type hangingKeys struct {
	*world
	asked chan struct{}
}

func (h hangingKeys) Identity(ctx context.Context, c cloud.Credentials) (cloud.Identity, error) {
	if _, ok := c.Keys(); !ok {
		return h.cloud.Identity(ctx, c)
	}
	h.asked <- struct{}{}
	<-ctx.Done()
	return cloud.Identity{}, ctx.Err()
}

// 4.8.3, 4.4.10: a cancel or a reject that lands as the sign-in's keys
// are checked closes the run at once, as it ends: the check is called
// off, its peer hung up on, nothing recorded of the sign-in, nothing
// applied.
func TestAnEndAsTheKeysAreCheckedClosesTheRunAtOnce(t *testing.T) {
	tests := []struct {
		name string
		end  func(*world) error
		want seam.State
	}{
		{"a cancel", func(w *world) error {
			_, err := w.run.Cancel(w.t.Context(), seam.ByYou, seam.ViaTerminal)
			return err
		}, seam.StateCancelled},
		{"a reject", func(w *world) error {
			_, err := w.run.Reject(w.t.Context(), w.state().Question, seam.ByYou, seam.ViaTerminal)
			return err
		}, seam.StateRejected},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, signInSetUp)
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{replace("aws_db_instance.main")})}, Results: succeeded(database)})
				asked := make(chan struct{}, 1)
				w.engine.Logins = hangingKeys{world: w, asked: asked}
				done := w.start()
				settle(time.Second)
				w.approve()
				settle(time.Second)
				s := sent{keys: w.deleteKeys(time.Hour, cloud.Identity{}), answer: make(chan error, 1)}
				w.door.sends <- s
				<-asked

				if err := tt.end(w); err != nil {
					t.Fatal(err)
				}
				closed := make(chan error, 1)
				select {
				case err := <-done:
					closed <- err
				case <-time.After(time.Second):
					t.Fatalf("the run still open a second after %s landed, want it closed at once", tt.name)
				}
				close := w.finish(closed)

				if close.End != tt.want || len(w.tg.Applied()) != 0 || len(events[seam.SignedIn](w)) != 0 {
					t.Errorf("the close = %s after %d applies, %d sign-ins; want %s, none of either", close.End, len(w.tg.Applied()), len(events[seam.SignedIn](w)), tt.want)
				}
				if err := <-s.answer; !errors.Is(err, context.Canceled) {
					t.Errorf("the take = %v, want called off", err)
				}
			})
		})
	}
}

// 5.5.8: end to end over the run's own socket, with the real listener:
// keys a view sends to the run's folder are checked, taken and the
// sign-in recorded, the round applies with them, and the socket is gone
// once the run closes.
func TestKeysSentOverTheSocketApplyTheRound(t *testing.T) {
	w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, signInSetUp)
	w.engine.Listen = nil
	w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{replace("aws_db_instance.main")})}, Results: succeeded(database)})
	w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
	done := w.start()
	within(t, func() bool { return w.state().AwaitsApproval() })
	w.approve()
	keys := w.deleteKeys(time.Hour, cloud.Identity{})
	folder := handoff.Folder(w.run.Dir())

	var err error
	within(t, func() bool {
		err = handoff.Send(t.Context(), folder, keys)
		return !errors.Is(err, handoff.ErrNotListening)
	})
	if err != nil {
		t.Fatalf("Send() = %v, want the keys taken", err)
	}
	close := w.finish(done)

	applied := w.tg.Applied()
	if close.End != seam.StateDone || len(applied) != 1 || applied[0].Keyed == nil {
		t.Fatalf("the close = %s after %v, want done, applied with keys", close.End, applied)
	}
	if gotID, gotSecret, gotToken := applied[0].Keyed.Keys.Reveal(); !slices.Equal([]string{gotID, gotSecret, gotToken}, revealed(keys)) {
		t.Errorf("the round applied with other keys than were sent")
	}
	if left, err := os.ReadDir(folder); err != nil || len(left) != 0 {
		t.Errorf("the sign-in's folder holds %v, %v once the run closed; want nothing", left, err)
	}
}

// within waits for ok, in real time, failing t where it isn't so within
// ten seconds.
func within(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("waited ten seconds, and it never came")
		}
	}
}

// 4.8.3: a cancel at the sign-in closes the run at once over the real
// listener too, while a peer of the user's own is connected that has sent
// nothing yet.
func TestACancelBehindAPeerStillSendingClosesTheRunAtOnce(t *testing.T) {
	w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, signInSetUp)
	w.engine.Listen = nil
	w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{replace("aws_db_instance.main")})}, Results: succeeded(database)})
	done := w.start()
	within(t, func() bool { return w.state().AwaitsApproval() })
	w.approve()
	sending(t, handoff.Folder(w.run.Dir()))
	time.Sleep(100 * time.Millisecond) // for the run to take the peer up

	began := time.Now()
	if _, err := w.run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	close := w.finish(done)

	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the run closed %v after its cancel, want at once", took.Round(time.Millisecond))
	}
	if close.End != seam.StateCancelled {
		t.Errorf("the close = %s, want cancelled", close.End)
	}
}

// sending is a peer of the test's own user connected to the run's socket
// once it's in folder, which sends nothing until the test ends.
func sending(t *testing.T, folder string) {
	t.Helper()
	var socket []os.DirEntry
	within(t, func() bool {
		socket, _ = os.ReadDir(folder)
		return len(socket) == 1
	})
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	peer, err := (&net.Dialer{}).DialContext(t.Context(), "unix", socket[0].Name())
	t.Chdir(wd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
}

// revealed are k's parts.
func revealed(k cloud.Keys) []string {
	id, secret, token := k.Reveal()
	return []string{id, secret, token}
}

// 4.4.10: a reject at the sign-in, after the click, ends the run rejected,
// nothing applied, and the run listens no more.
func TestARejectAtTheSignInEndsTheRunAndItsListening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := signingIn(t)

		if _, err := w.run.Reject(t.Context(), w.state().Question, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		close := w.finish(done)

		if close.End != seam.StateRejected || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d applies, want rejected, nothing applied", close.End, len(w.tg.Applied()))
		}
		if err := w.give(w.deleteKeys(time.Hour, cloud.Identity{})); !errors.Is(err, errNotListening) {
			t.Errorf("give() once closed = %v, want the run no longer listening", err)
		}
	})
}

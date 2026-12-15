package record_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// notWaiting is the refusal err is, failing the test where err isn't one.
func notWaiting(t *testing.T, err error) *record.NotWaitingError {
	t.Helper()
	refusal, ok := errors.AsType[*record.NotWaitingError](err)
	if !ok {
		t.Fatalf("error = %v, want a *NotWaitingError", err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindNotWaiting {
		t.Errorf("error's kind = %q, want not_waiting", kind)
	}
	return refusal
}

func plansLeft(t *testing.T, run *record.Run) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(run.Dir(), "rounds"))
	return !errors.Is(err, os.ErrNotExist)
}

// withPlan saves a plan file for unit in round 1, as Terragrunt does.
func withPlan(t *testing.T, run *record.Run, u unit.Path) {
	t.Helper()
	planFile(t, run, 1, u)
}

// count is how many of the run's events are of type typ.
func count(t *testing.T, run *record.Run, typ seam.Type) int {
	t.Helper()
	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for _, e := range entries {
		if e.Event.Type() == typ {
			n++
		}
	}
	return n
}

func TestApproveLandsTheClickOnTheQuestionItNames(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)

	st, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaPrompt)

	if err != nil {
		t.Fatalf("Approve() error = %v", err)
	}
	want := seam.Answered{Question: q1, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaPrompt}
	if st.State != seam.StateApplying || st.Answer == nil || st.Answer.Answered != want {
		t.Errorf("Approve() = %s answered %+v, want applying, answered %+v", st.State, st.Answer, want)
	}
}

// 5.1.6: a question that needs the delete sign-in its tier names, where
// that isn't set up, approves nothing: the refusal names the run, its kind
// config, and the run still waits, to be rejected, cancelled or expire.
func TestApproveRefusesAQuestionWhoseSignInIsntSetUp(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	ask := asks(1, seam.NeedClickAndSignin)
	ask.SignInMissing, ask.SignIn = true, "acme-prod-delete"
	appendAll(t, run, summary(1, 1, seam.NeedClickAndSignin, api), ask)

	_, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

	refusal, ok := errors.AsType[*record.SignInMissingError](err)
	if !ok || refusal.Run.Code != run.Code() {
		t.Fatalf("Approve() error = %v, want a *SignInMissingError naming the run", err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("error's kind = %q, want config", kind)
	}
	if st, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil || st.State != seam.StateRejected {
		t.Errorf("Reject() after = %s, %v; want the run still waiting, and rejected", st.State, err)
	}
}

// A question from a record 0.3.0 wrote where the tier named no delete
// sign-in, carrying signin_missing and no profile, is refused as one whose
// sign-in isn't set up: its need was fixed as the run started, so only a
// new plan can be approved, never a sign-in to no profile.
func TestApproveRefusesAnOldQuestionThatCarriesSignInMissing(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	appendAll(t, run, summary(1, 1, seam.NeedClickAndSignin, api))
	writeRaw(t, eventsFile(run), `{"type":"ApprovalWaiting","time":"2026-11-17T14:01:00Z","payload":`+
		`{"round":1,"needs":"click_and_signin","expires_at":"2026-11-17T15:00:00Z","signin_missing":true}}`+"\n")

	st, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

	if _, ok := errors.AsType[*record.SignInMissingError](err); !ok || st.State == seam.StateSigningIn {
		t.Errorf("Approve() = %s, %v; want a *SignInMissingError, the run not signing in", st.State, err)
	}
}

func TestApproveTakesAPlansOffer(t *testing.T) {
	run := offeredPlan(t, openStore(t, newClock()), api)

	st, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

	if err != nil || st.State != seam.StateApplying || !st.Holds() {
		t.Errorf("Approve() of a plan's offer = %s holding %v, %v, want applying, holding its units", st.State, st.Holds(), err)
	}
}

// 4.2.5: taken, an offer is an apply that must hold its units.
func TestTakingAnOfferIsRefusedWhileAnotherRunHoldsItsUnits(t *testing.T) {
	s := openStore(t, newClock())
	offer := offeredPlan(t, s, api)
	holder := waitingRun(t, s, seam.NeedClick, api)

	_, err := offer.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

	overlap, ok := errors.AsType[*record.OverlapError](err)
	if !ok || overlap.Run.Code != holder.Code() {
		t.Fatalf("Approve() of the offer error = %v, want an overlap naming %s", err, holder.Code())
	}
	if got := stateOf(t, offer).State; got != seam.StatePlanned {
		t.Errorf("the offer after a refused approve is %s, want it still planned", got)
	}
}

// 5.4.6: approve on a run neither waiting for the click nor holding a plan's
// offer approves nothing, and says what the run is doing or how it ended.
func TestApproveRefusesARunThatIsntWaiting(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, run *record.Run)
		want    seam.State
	}{
		{name: "planning", arrange: func(*testing.T, *record.Run) {}, want: seam.StatePlanning},
		{name: "waiting for the sign-in", arrange: func(t *testing.T, run *record.Run) {
			appendAll(t, run, summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin))
			approve(t, run, q1)
		}, want: seam.StateSigningIn},
		{name: "done", arrange: func(t *testing.T, run *record.Run) {
			appendAll(t, run, summary(1, 1, seam.NeedNone, api), finished(seam.StateDone))
		}, want: seam.StateDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startRun(t, openStore(t, newClock()), apply(api))
			tt.arrange(t, run)

			_, err := run.Approve(t.Context(), q1, seam.ByAgent, seam.ViaPrompt)

			if got := notWaiting(t, err).Run.State; got != tt.want {
				t.Errorf("Approve() refused a run that's %s, want it %s", got, tt.want)
			}
		})
	}
}

// 4.4.8: a later answer is told what happened, as already approved 14:10.
func TestASecondApproveIsToldOfTheFirst(t *testing.T) {
	clk := newClock()
	run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
	clk.advance(10 * time.Minute)
	approve(t, run, q1)
	clk.advance(time.Minute)

	_, err := run.Approve(t.Context(), q1, seam.ByAgent, seam.ViaPrompt)

	got := notWaiting(t, err).Answered
	if got == nil || got.Answered.Answer != seam.AnswerApproved || !got.At.Equal(epoch.Add(10*time.Minute)) ||
		got.Answered.By != seam.ByYou {
		t.Errorf("the refusal's answer = %+v, want approved by you at %v", got, epoch.Add(10*time.Minute))
	}
}

// An answer names its question: one meant for round 1's lands on no later
// question, and is told how round 1's was answered and what waits now.
func TestAnAnswerToAQuestionSincePassedIsRefused(t *testing.T) {
	clk := newClock()
	run := startRun(t, openStore(t, clk), apply(database, etl))
	appendAll(t, run, summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick))
	clk.advance(10 * time.Minute)
	approve(t, run, q1)
	appendAll(t, run, seam.RoundFinished{Round: 1, Applied: []unit.Path{database}, Waiting: []seam.UnitWait{waits(etl)}},
		summary(2, 2, seam.NeedClick, etl), asks(2, seam.NeedClick))

	_, err := run.Approve(t.Context(), q1, seam.ByAgent, seam.ViaPrompt)

	refusal := notWaiting(t, err)
	if refusal.Asked != q1 || refusal.Answered == nil || refusal.Answered.Answered.By != seam.ByYou ||
		!refusal.Answered.At.Equal(epoch.Add(10*time.Minute)) {
		t.Errorf("the refusal = asked %+v, answered %+v, want round 1's question, approved by you at %v",
			refusal.Asked, refusal.Answered, epoch.Add(10*time.Minute))
	}
	if refusal.Run.State != seam.StateWaiting || refusal.Run.Question != q2 {
		t.Errorf("the refusal's run = %s asking %+v, want round 2's question waiting, %+v",
			refusal.Run.State, refusal.Run.Question, q2)
	}
	if got := stateOf(t, run); got.State != seam.StateWaiting || got.Answer != nil {
		t.Errorf("the run after a stale approve = %s answered %+v, want round 2's question unanswered", got.State, got.Answer)
	}
}

// 4.S9: a Yes given after the plan expired approves nothing; the run has
// expired, at its plan's expiry.
func TestALateApproveFindsTheRunExpired(t *testing.T) {
	clk := newClock()
	run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
	withPlan(t, run, api)
	clk.advance(61 * time.Minute)

	_, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaPrompt)

	refusal := notWaiting(t, err)
	expiry := epoch.Add(time.Hour)
	if refusal.Run.State != seam.StateExpired || refusal.Answered == nil || !refusal.Answered.At.Equal(expiry) {
		t.Errorf("Approve() after the expiry refused a run %s, answered %+v, want expired at %v",
			refusal.Run.State, refusal.Answered, expiry)
	}
	if got := stateOf(t, run).State; got != seam.StateExpired {
		t.Errorf("the run after a late approve is %s, want the expiry recorded", got)
	}
	if plansLeft(t, run) {
		t.Error("an expired run kept its plan files, want them deleted")
	}
}

// An answer that finds the run dead or its question lapsed records that
// first. Where that close's plan files can't go, the answer is still told
// it found the run not waiting, beside the close's failure.
func TestAnAnswersRefusalIsntHiddenByWhatItRecordedFirst(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, s *record.Store, clk *clock) *record.Run
		want    seam.State
	}{
		{name: "a dead run", arrange: func(t *testing.T, s *record.Store, _ *clock) *record.Run {
			run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
			if err := lease.Close(); err != nil {
				t.Fatal(err)
			}
			return run
		}, want: seam.StateFailed},
		{name: "a lapsed question", arrange: func(t *testing.T, s *record.Store, clk *clock) *record.Run {
			run := waitingRun(t, s, seam.NeedClick, api)
			clk.advance(61 * time.Minute)
			return run
		}, want: seam.StateExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := newClock()
			run := tt.arrange(t, openStore(t, clk), clk)
			stuckPlan(t, run, api)

			_, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

			if refusal := notWaiting(t, err); refusal.Run.State != tt.want {
				t.Errorf("Approve() refused a run %s, want %s", refusal.Run.State, tt.want)
			}
			if got := recordedAs(t, err); got.Run.State != tt.want {
				t.Errorf("Approve() recorded the run %s first, want %s", got.Run.State, tt.want)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindNotWaiting {
				t.Errorf("Approve() error's kind = %q, want not_waiting, the refusal's", kind)
			}
		})
	}
}

// Reject answers the click or a plan's offer.
func TestRejectEndsARunThatAsks(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, s *record.Store) *record.Run
	}{
		{name: "waiting for the click", arrange: func(t *testing.T, s *record.Store) *record.Run {
			return waitingRun(t, s, seam.NeedClick, api)
		}},
		{name: "a plan's offer", arrange: func(t *testing.T, s *record.Store) *record.Run {
			return offeredPlan(t, s, api)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := tt.arrange(t, openStore(t, newClock()))
			withPlan(t, run, api)

			st, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

			if err != nil || st.State != seam.StateRejected {
				t.Errorf("Reject() = %s, %v, want rejected", st.State, err)
			}
			if plansLeft(t, run) {
				t.Error("a rejected run kept its plan files, want them deleted")
			}
		})
	}
}

// 4.4.10: once the click has taken a run on to its sign-in, a reject still
// lands, and ends the run rejected, its plan files deleted; nothing then
// signs it in.
func TestARejectAtTheSignInEndsTheRunRejected(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClickAndSignin, api)
	approve(t, run, q1)

	st, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

	if err != nil || st.State != seam.StateRejected {
		t.Fatalf("Reject() while signing in = %s, %v, want rejected", st.State, err)
	}
	if a := st.AnswerTo(q1); a == nil || a.Answered.Answer != seam.AnswerRejected {
		t.Errorf("the answer to q1 = %+v, want the reject", a)
	}
	if plansLeft(t, run) {
		t.Error("a run rejected at its sign-in kept its plan files, want them deleted")
	}
	if _, err := run.SignIn(t.Context(), "acme-prod-delete"); notWaiting(t, err).Run.State != seam.StateRejected {
		t.Errorf("SignIn() after the reject = %v, want refused, the run rejected", err)
	}
}

// An answer is by someone, from somewhere: one by no one or from nowhere is
// refused before it's checked against the run.
func TestAnAnswerNamesWhoAndWhere(t *testing.T) {
	tests := []struct {
		name string
		by   seam.By
		via  seam.Via
	}{
		{"by no one", "", seam.ViaTerminal},
		{"from nowhere", seam.ByYou, ""},
		{"by someone it doesn't know", "someone", seam.ViaTerminal},
	}
	answers := map[string]func(*record.Run, seam.By, seam.Via) error{
		"Approve": func(r *record.Run, by seam.By, via seam.Via) error {
			_, err := r.Approve(t.Context(), q1, by, via)
			return err
		},
		"Reject": func(r *record.Run, by seam.By, via seam.Via) error {
			_, err := r.Reject(t.Context(), q1, by, via)
			return err
		},
		"Cancel": func(r *record.Run, by seam.By, via seam.Via) error {
			_, err := r.Cancel(t.Context(), by, via)
			return err
		},
	}
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
	for name, answer := range answers {
		for _, tt := range tests {
			t.Run(name+" "+tt.name, func(t *testing.T) {
				if err := answer(run, tt.by, tt.via); !errors.Is(err, seam.ErrUnknownValue) {
					t.Errorf("%s() %s error = %v, want ErrUnknownValue", name, tt.name, err)
				}
			})
		}
	}
	if got := stateOf(t, run).State; got != seam.StateWaiting {
		t.Errorf("the run after answers by no one is %s, want it still waiting", got)
	}
}

// 5.2.4: only a person rejects.
func TestTheAgentCantReject(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)

	_, err := run.Reject(t.Context(), q1, seam.ByAgent, seam.ViaApprove)

	if !errors.Is(err, record.ErrAgentReject) {
		t.Fatalf("Reject() by the agent error = %v, want ErrAgentReject", err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindUsage {
		t.Errorf("its kind = %q, want usage", kind)
	}
	if got := stateOf(t, run).State; got != seam.StateWaiting {
		t.Errorf("the run after the agent's reject is %s, want it still waiting", got)
	}
}

// 4.S15, 4.8.3: cancelling a run that waits on a person ends it at once.
func TestCancelEndsARunThatWaitsAtOnce(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, s *record.Store) *record.Run
	}{
		{name: "for the click", arrange: func(t *testing.T, s *record.Store) *record.Run {
			return waitingRun(t, s, seam.NeedClick, api)
		}},
		{name: "for the sign-in", arrange: func(t *testing.T, s *record.Store) *record.Run {
			run := waitingRun(t, s, seam.NeedClickAndSignin, api)
			approve(t, run, q1)
			return run
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := tt.arrange(t, openStore(t, newClock()))
			withPlan(t, run, api)

			st, err := run.Cancel(t.Context(), seam.ByAgent, seam.ViaTerminal)

			if err != nil || st.State != seam.StateCancelled || st.Holds() {
				t.Errorf("Cancel() = %s holding %v, %v, want cancelled, holding nothing", st.State, st.Holds(), err)
			}
			if plansLeft(t, run) {
				t.Error("a cancelled run kept its plan files, want them deleted")
			}
		})
	}
}

// A run cancelled while it plans lets its plans finish, holding its units,
// but changes none of them, so a plan of them may run.
func TestCancelWhilePlanningChangesNothing(t *testing.T) {
	s := openStore(t, newClock())
	run := startRun(t, s, apply(api))

	st, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)

	if err != nil || st.State != seam.StateCancelling || !st.Holds() || st.Changing() {
		t.Fatalf("Cancel() while planning = %s holding %v changing %v, %v, want cancelling, holding, changing nothing",
			st.State, st.Holds(), st.Changing(), err)
	}
	if st.Cancel == nil || st.Cancel.While != seam.StatePlanning {
		t.Errorf("the cancel = %+v, want it to say the run was planning", st.Cancel)
	}
	startRun(t, s, plan(api))
}

// 4.S14: cancelling a run that's applying asks its process to let its
// running units finish; a second cancel is told of the first.
func TestCancelLetsARunningRunFinish(t *testing.T) {
	clk := newClock()
	run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
	approve(t, run, q1)
	clk.advance(17 * time.Minute)

	st, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)
	if err != nil || st.State != seam.StateCancelling || !st.Changing() {
		t.Fatalf("Cancel() = %s changing %v, %v, want cancelling, still changing", st.State, st.Changing(), err)
	}
	_, err = run.Cancel(t.Context(), seam.ByAgent, seam.ViaTerminal)

	refused := notWaiting(t, err).Run
	if refused.Cancel == nil || !refused.Cancel.At.Equal(epoch.Add(17*time.Minute)) {
		t.Errorf("the second cancel's refusal holds cancel %+v, want the first, at %v", refused.Cancel, epoch.Add(17*time.Minute))
	}
}

func TestCancelRefusesARunThatHasEnded(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	appendAll(t, run, finished(seam.StateDone))

	_, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)

	if got := notWaiting(t, err).Run.State; got != seam.StateDone {
		t.Errorf("Cancel() refused a run that's %s, want done", got)
	}
}

func TestSignInMovesARunOnToApply(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), destroy(api))
	appendAll(t, run, summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin))
	approve(t, run, q1)

	st, err := run.SignIn(t.Context(), "acme-prod-delete")

	if err != nil || st.State != seam.StateDestroying {
		t.Errorf("SignIn() = %s, %v, want destroying", st.State, err)
	}
}

func TestSignInRefusesARunThatDoesntWaitForIt(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClickAndSignin, api)

	_, err := run.SignIn(t.Context(), "acme-prod-delete")

	if got := notWaiting(t, err).Run.State; got != seam.StateWaiting {
		t.Errorf("SignIn() refused a run that's %s, want waiting", got)
	}
}

// 4.4.4: a lapsed question is recorded expired once, however many look.
func TestALapsedQuestionIsRecordedExpiredOnce(t *testing.T) {
	clk := newClock()
	run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
	clk.advance(2 * time.Hour)

	stateOf(t, run)
	st := stateOf(t, run)

	if st.State != seam.StateExpired || count(t, run, seam.TypeAnswered) != 1 {
		t.Errorf("the lapsed run read twice = %s, %d answers, want expired, once", st.State, count(t, run, seam.TypeAnswered))
	}
}

// 4.4.4: a run that asks nothing never lapses, however late it's read.
func TestARunThatAsksNothingNeverExpires(t *testing.T) {
	clk := newClock()
	run := startRun(t, openStore(t, clk), apply(api))
	clk.advance(48 * time.Hour)

	if st := stateOf(t, run); st.State != seam.StatePlanning || count(t, run, seam.TypeAnswered) != 0 {
		t.Errorf("a run that asks nothing, read past any expiry = %s, %d answers, want planning, none", st.State, count(t, run, seam.TypeAnswered))
	}
}

// 4.4.4, 4.4.5: a question past its plan's expiry is recorded expired by
// whoever looks first, the run's process or not, so a lapsed run never
// reads waiting nor holds its units while its process sleeps.
func TestALapsedQuestionIsRecordedExpiredByWhoeverLooks(t *testing.T) {
	tests := []struct {
		name string
		// look readies a look at s, which is made once lapsed's question
		// has lapsed.
		look func(t *testing.T, s *record.Store, lapsed *record.Run) func() error
	}{
		{"State", func(t *testing.T, _ *record.Store, lapsed *record.Run) func() error {
			t.Helper()
			return func() error {
				_, err := lapsed.State(t.Context())
				return err
			}
		}},
		{"List", func(t *testing.T, s *record.Store, _ *record.Run) func() error {
			t.Helper()
			return func() error {
				_, err := s.List(t.Context())
				return err
			}
		}},
		{"a start over its units", func(t *testing.T, s *record.Store, _ *record.Run) func() error {
			t.Helper()
			return func() error {
				_, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
				if err == nil {
					_ = lease.Close()
				}
				return err
			}
		}},
		{"an offer taken over its units", func(t *testing.T, s *record.Store, _ *record.Run) func() error {
			t.Helper()
			offer := startRun(t, s, plan(api))
			later, waits := summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)
			later.ExpiresAt, waits.ExpiresAt = epoch.Add(3*time.Hour), epoch.Add(3*time.Hour)
			appendAll(t, offer, later, waits)
			return func() error {
				_, err := offer.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
				return err
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := newClock()
			s := openStore(t, clk)
			lapsed := waitingRun(t, s, seam.NeedClick, api)
			look := tt.look(t, s, lapsed)
			clk.advance(2 * time.Hour)

			if err := look(); err != nil {
				t.Errorf("error = %v, want none", err)
			}

			if st := folded(t, lapsed); st.State != seam.StateExpired || count(t, lapsed, seam.TypeAnswered) != 1 {
				t.Errorf("the lapsed run's record folds to %s, %d answers, want its expiry recorded once", st.State, count(t, lapsed, seam.TypeAnswered))
			}
		})
	}
}

// 4.4.4: a follower of a run whose question lapses sees it expire, its
// process still there.
func TestAFollowerSeesALapsedQuestionExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newClock()
		run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
		f := follow(t, run)
		defer f.stop()
		synctest.Wait()

		clk.advance(2 * time.Hour)
		synctest.Sleep(2 * time.Second)

		want := []seam.Type{seam.TypeRunStarted, seam.TypeSummary, seam.TypeApprovalWaiting, caughtUp, seam.TypeAnswered}
		if got := f.seen(); !slices.Equal(got, want) {
			t.Errorf("Follow() of a run whose question lapsed gave %v, want %v", got, want)
		}
	})
}

// 4.4.5: a Yes that would land only once the plan has expired, as one can
// while the offer's check settles the runs in its way, approves nothing.
func TestAYesThatWouldLandPastTheExpiryApprovesNothing(t *testing.T) {
	clk := newClock()
	s := openStore(t, clk)
	startRun(t, s, apply(etl))
	offer := offeredPlan(t, s, api)
	clk.advance(time.Hour - time.Minute)
	clk.ticking(time.Minute)

	_, err := offer.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

	clk.ticking(0)
	if refusal := notWaiting(t, err); refusal.Run.State != seam.StateExpired {
		t.Errorf("Approve() as the plan expires refused a run %s, want it expired", refusal.Run.State)
	}
	if st := folded(t, offer); st.State != seam.StateExpired || count(t, offer, seam.TypeAnswered) != 1 {
		t.Errorf("the offer's record folds to %s, %d answers, want its expiry alone", st.State, count(t, offer, seam.TypeAnswered))
	}
}

// 4.4.5: a Yes is stamped at the time it was checked against the expiry, so
// one checked just before the plan expires lands before it, never at it.
func TestAYesIsStampedWhenItWasCheckedAgainstTheExpiry(t *testing.T) {
	for early := time.Millisecond; early <= 8*time.Millisecond; early += time.Millisecond {
		t.Run(early.String(), func(t *testing.T) {
			clk := newClock()
			run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
			clk.advance(time.Hour - early)
			clk.ticking(time.Millisecond)

			st, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

			clk.ticking(0)
			if err != nil {
				if refusal := notWaiting(t, err); refusal.Run.State != seam.StateExpired {
					t.Errorf("Approve() refused a run %s, want it expired", refusal.Run.State)
				}
				return
			}
			if yes := st.AnswerTo(q1); yes == nil || !yes.At.Before(st.ExpiresAt) {
				t.Errorf("Approve() landed %+v, the plan expiring at %s, want it stamped before the expiry", yes, st.ExpiresAt)
			}
		})
	}
}

// 4.6.6: an answer lands on a run whose lease can't be probed, its process
// taken as alive, so nothing closes the run first.
func TestAnswersLandOnARunWhoseLeaseCantBeProbed(t *testing.T) {
	tests := []struct {
		name   string
		need   seam.Need
		before func(t *testing.T, run *record.Run)
		answer func(t *testing.T, run *record.Run) (record.RunState, error)
		want   seam.State
	}{
		{"Approve", seam.NeedClick, func(*testing.T, *record.Run) {},
			func(t *testing.T, run *record.Run) (record.RunState, error) {
				t.Helper()
				return run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
			}, seam.StateApplying},
		{"Reject", seam.NeedClick, func(*testing.T, *record.Run) {},
			func(t *testing.T, run *record.Run) (record.RunState, error) {
				t.Helper()
				return run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
			}, seam.StateRejected},
		{"Cancel", seam.NeedClick, func(*testing.T, *record.Run) {},
			func(t *testing.T, run *record.Run) (record.RunState, error) {
				t.Helper()
				return run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)
			}, seam.StateCancelled},
		{"SignIn", seam.NeedClickAndSignin, func(t *testing.T, run *record.Run) {
			t.Helper()
			approve(t, run, q1)
		}, func(t *testing.T, run *record.Run) (record.RunState, error) {
			t.Helper()
			return run.SignIn(t.Context(), "acme-prod-delete")
		}, seam.StateApplying},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, lease, err := openStore(t, newClock()).Start(t.Context(), apply(api), record.Facts{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			appendAll(t, run, summary(1, 1, tt.need, api), asks(1, tt.need))
			tt.before(t, run)
			if err := lease.Close(); err != nil {
				t.Fatal(err)
			}
			unprobeable(t, run)

			st, err := tt.answer(t, run)

			if err != nil || st.State != tt.want {
				t.Errorf("%s() on a run whose lease can't be probed = %s, %v, want %s", tt.name, st.State, err, tt.want)
			}
		})
	}
}

// 4.4.8: two answers can't both land; the first wins, and the other is told
// what happened. A click that takes the run on to its sign-in is followed
// by one reject at most, which ends it (4.4.10).
func TestAnswersRacingLetTheFirstWin(t *testing.T) {
	for _, need := range []seam.Need{seam.NeedClick, seam.NeedClickAndSignin} {
		t.Run(string(need), func(t *testing.T) {
			for race := range 5 {
				stateDir := t.TempDir()
				run := waitingRun(t, openStoreIn(t, stateDir, newClock()), need, api)
				const answers = 8
				var (
					wg    sync.WaitGroup
					ready = make(chan struct{})
					errs  = make([]error, answers)
				)
				for i := range answers {
					handle := reopened(t, stateDir, run)
					wg.Go(func() {
						<-ready
						if i%2 == 0 {
							_, errs[i] = handle.Approve(t.Context(), q1, seam.ByAgent, seam.ViaPrompt)
						} else {
							_, errs[i] = handle.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
						}
					})
				}
				close(ready)
				wg.Wait()

				recorded := answersOf(t, run)
				var landed int
				for i, err := range errs {
					if err == nil {
						landed++
						continue
					}
					refusal, ok := errors.AsType[*record.NotWaitingError](err)
					if !ok || refusal.Answered == nil || !slices.Contains(recorded, refusal.Answered.Answered) {
						t.Errorf("race %d: answer %d's error = %v, want told of an answer that landed, of %+v", race, i, err, recorded)
					}
				}
				want := 1
				if need == seam.NeedClickAndSignin && len(recorded) > 0 && recorded[0].Answer == seam.AnswerApproved {
					want = 2
				}
				if landed != want || len(recorded) != want || want == 2 && recorded[1].Answer != seam.AnswerRejected {
					t.Errorf("race %d: %d answers landed, recorded %+v; want the first alone, or the click and one reject at its sign-in", race, landed, recorded)
				}
			}
		})
	}
}

// 4.4.8: answers from separate processes, the person's terminal and the
// agent's approve, land one only.
func TestAnswersFromSeparateProcessesLetTheFirstWin(t *testing.T) {
	stateDir := t.TempDir()
	run := waitingRun(t, openStoreIn(t, stateDir, newClock()), seam.NeedClick, api)
	const answers = 6
	outs := make([]string, answers)
	var wg sync.WaitGroup
	for i := range answers {
		answer := again(t, "approve", "-record.dir="+stateDir, "-record.code="+string(run.Code()))
		wg.Go(func() {
			out, err := answer.Output()
			if err != nil {
				t.Errorf("answer %d: %v", i, err)
			}
			outs[i] = said(out)
		})
	}
	wg.Wait()

	var landed int
	for _, out := range outs {
		if out == "landed" {
			landed++
		}
	}
	if landed != 1 || count(t, run, seam.TypeAnswered) != 1 {
		t.Errorf("answers from %d processes: %v, %d recorded, want one landed and recorded", answers, outs,
			count(t, run, seam.TypeAnswered))
	}
}

func TestAnAnswerToARunWhoseProcessHasGoneFindsItFailed(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

	if got := notWaiting(t, err).Run.State; got != seam.StateFailed {
		t.Errorf("Approve() refused a run that's %s, want failed, its process gone", got)
	}
}

// answersOf are the answers run's record holds, in order.
func answersOf(t *testing.T, run *record.Run) []seam.Answered {
	t.Helper()
	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}
	var out []seam.Answered
	for _, e := range entries {
		if a, ok := e.Event.(seam.Answered); ok {
			out = append(out, a)
		}
	}
	return out
}

package cli_test

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// press is the keys pressed at approve's question, one at a time, then
// what follows once its answer is in: then, where it's given, and,
// standing in for the run's process, closed, where it has events.
type press struct {
	keys   string
	then   func()
	closed []seam.Event
}

// approving runs terrace approve k7f2 in a terminal in w, pressing p's
// keys once its question is drawn, and is its exit status, stdout and
// stderr.
func approving(t *testing.T, w *world, run *record.Run, p press) (int, string, string) {
	t.Helper()
	scr := &screen{cols: 108, rows: 40}
	w.screen, w.terminals = scr, cli.Terminals{Stdin: true, Stdout: true}
	w.env = map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}
	out := &drawnOut{shown: make(chan struct{})}
	alongside(t, func() {
		select {
		case <-out.shown:
		case <-t.Context().Done():
			return
		}
		for _, key := range p.keys {
			select {
			case scr.keys.c <- terminal.Key{Kind: terminal.KeyRune, Rune: key, At: w.clock.Now().Add(time.Second)}:
			case <-t.Context().Done():
				return
			}
		}
		if p.then == nil && len(p.closed) == 0 {
			return
		}
		var st record.RunState
		for st.Answer == nil {
			var err error
			if st, err = run.State(t.Context()); err != nil {
				t.Error(err)
				return
			}
			select {
			case <-time.After(5 * time.Millisecond):
			case <-t.Context().Done():
				return
			}
		}
		// The state reads without the run's lock, so an answer shows before
		// its transaction is done: a second answer, refused and writing
		// nothing, waits on the lock for it.
		_, err := run.Reject(t.Context(), st.Question, seam.ByYou, seam.ViaTerminal)
		if _, ok := errors.AsType[*record.NotWaitingError](err); !ok {
			t.Errorf("a second answer's error = %v, want a *NotWaitingError", err)
			return
		}
		if p.then != nil {
			p.then()
		}
		for _, ev := range p.closed {
			if _, _, err := run.Append(t.Context(), ev); err != nil {
				t.Errorf("Append(%s) error = %v", ev.Type(), err)
			}
		}
	})
	var stderr bytes.Buffer
	root := cli.NewRootCommand(w.deps())
	root.SetOut(out)
	root.SetErr(&stderr)
	code := cli.Execute(t.Context(), root, []string{"approve", "k7f2"}, cli.Shower{Stderr: &stderr, Zone: zone})
	return code, out.String(), stderr.String()
}

// rejected is the close of a run rejected at its question.
var rejected = seam.RunFinished{End: seam.StateRejected, Round: 1, Rounds: 1, Duration: time.Minute}

// 5.4.1: approve, run by the person in a terminal, prints the round's plan
// under the run's title and asks its question; a lands the click from
// approve, and a click-only run ends on how to follow it, exiting 0.
func TestApproveInATerminalAsksAndEndsOnHowToFollow(t *testing.T) {
	w := newWorld(t)
	run := w.waiting(seam.NeedClick)

	code, out, _ := approving(t, w, run, press{keys: "a"})

	if code != 0 {
		t.Errorf("terrace approve = %d, want 0", code)
	}
	for _, want := range []string{"terrace  apply acme-prod/production", "Nothing will be destroyed. Apply 4 changes across 2 units?  approved", "watch the apply", "terrace watch k7f2"} {
		if !strings.Contains(out, want) {
			t.Errorf("terrace approve wrote no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "started ") {
		t.Errorf("terrace approve drew the run before its summary:\n%s", out)
	}
	st, err := run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.State != seam.StateApplying || st.Answer == nil || st.Answer.Answered.Via != seam.ViaApprove || st.Answer.Answered.By != seam.ByYou {
		t.Errorf("the run after approve = %s, %+v; want applying, approved by you from approve", st.State, st.Answer)
	}
}

// 5.2.4: r at approve's question rejects the run, which closes as
// rejected, and approve exits as the run ended (3.5.6).
func TestApproveInATerminalRejectsWithR(t *testing.T) {
	w := newWorld(t)
	run := w.waiting(seam.NeedClick)

	code, out, _ := approving(t, w, run, press{keys: "r", closed: []seam.Event{rejected}})

	if code != 5 || !strings.Contains(out, "rejected") {
		t.Errorf("terrace approve = %d,\n%s\nwant 5 and the run rejected", code, out)
	}
	if st, err := run.State(t.Context()); err != nil || st.State != seam.StateRejected {
		t.Errorf("the run after approve = %s, %v; want rejected", st.State, err)
	}
}

// 9.3.5: an answer that took, though what followed its write failed,
// settles as it took, and approve says on stderr, once its view is closed,
// what failed after.
func TestAnAnswerThatTookThoughWhatFollowedFailedSaysSo(t *testing.T) {
	w := newWorld(t)
	run := w.waiting(seam.NeedClick)
	if err := os.Chmod(run.Dir(), 0o500); err != nil {
		t.Fatal(err)
	}
	reopen := func() { _ = os.Chmod(run.Dir(), 0o700) }
	t.Cleanup(reopen)

	code, out, stderr := approving(t, w, run, press{keys: "r", then: reopen, closed: []seam.Event{rejected}})

	if code != 5 || !strings.Contains(out, "rejected") {
		t.Errorf("terrace approve = %d,\n%s\nwant 5 and the run rejected", code, out)
	}
	if !strings.HasPrefix(stderr, "terrace: the answer is recorded, but the record reported a failure beside it: ") || !strings.Contains(stderr, "permission denied") {
		t.Errorf("terrace approve's stderr = %q, want what failed after the answer", stderr)
	}
}

// 4.2.5: a plan's offer taken while another run holds its units isn't
// taken: the offer stays up, saying which run holds them, to be tried
// again once it's done or left standing, as q leaves it, exiting 0.
func TestAnOfferHeldByAnotherRunStaysUp(t *testing.T) {
	w := newWorld(t)
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick}
	run := w.start(started(config.VerbPlan), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt})
	holding := w.start(started(config.VerbApply))

	code, out, stderr := approving(t, w, run, press{keys: "aq"})

	if held := string(holding.Code()) + " is using some of these units: press a again once it's finished"; code != 0 || !strings.Contains(out, held) {
		t.Errorf("terrace approve = %d, %q,\n%s\nwant 0, the offer up, saying %q", code, stderr, out, held)
	}
	if st, err := run.State(t.Context()); err != nil || st.State != seam.StatePlanned || st.OfferTaken {
		t.Errorf("the run after approve = %s, offer taken %t, %v; want its offer standing", st.State, st.OfferTaken, err)
	}
}

// 9.3.5, 5.2.3, 4.2.5: an answer's outcome reads the record's refusals
// first: one that lost settles the answer that won, a question gone or an
// approval nothing can give lands nothing, and another run holding an
// offer's units keeps the offer up. A failure the record reported beside
// it says the answer is recorded only where it followed this answer's own
// write; beside a refusal, or another's write, it says no more than that a
// failure was reported.
func TestAnAnswersOutcomeReadsTheRecordsRefusalsFirst(t *testing.T) {
	q := seam.Question{Round: 1, Seq: 1}
	answer := func(a seam.Answer, by seam.By) record.Answer {
		return record.Answer{Answered: seam.Answered{Question: q, Answer: a, By: by, Via: seam.ViaTerminal}, At: epoch}
	}
	mine, theirs, expired := answer(seam.AnswerApproved, seam.ByYou), answer(seam.AnswerRejected, seam.ByAgent), answer(seam.AnswerExpired, "")
	entry := func(a record.Answer) *seam.Entry { return &seam.Entry{Time: a.At, Event: a.Answered} }
	beside := func(a record.Answer) *record.RecordedError {
		return &record.RecordedError{Entry: *entry(a), Err: errors.New("write state.json: permission denied")}
	}
	lost := func(a *record.Answer) *record.NotWaitingError { return &record.NotWaitingError{Asked: q, Answered: a} }
	failed := errors.New("write events.jsonl: no space left on device")
	const recorded, reported = "the answer is recorded, but the record reported a failure beside it", "the record reported a failure beside the answer"
	tests := []struct {
		name      string
		st        record.RunState
		err       error
		want      *seam.Entry
		warn      string
		held, end bool
	}{
		{"taken", record.RunState{Answer: &mine}, nil, entry(mine), "", false, false},
		{"taken, a failure beside it", record.RunState{}, beside(mine), entry(mine), recorded, false, false},
		{"lost to another answer", record.RunState{}, lost(&theirs), entry(theirs), "", false, false},
		{"lost to an expiry whose write failed after", record.RunState{}, errors.Join(lost(&expired), beside(expired)), entry(expired), reported, false, false},
		{"the question gone", record.RunState{}, lost(nil), nil, "", false, false},
		{"nothing can approve it", record.RunState{}, &record.SignInMissingError{}, nil, "", false, false},
		{"nothing can approve it, an expiry's write failing after", record.RunState{}, errors.Join(&record.SignInMissingError{}, beside(expired)), nil, reported, false, false},
		{"held by another run", record.RunState{}, &record.OverlapError{Run: record.RunState{RunStarted: seam.RunStarted{Code: "m2x9"}}}, nil, "", true, false},
		{"failed", record.RunState{}, failed, nil, "", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, warn, err := cli.Outcome(tt.st, tt.err, q, seam.ByYou)
			held, isHeld := errors.AsType[*flow.HeldError](err)
			if !reflect.DeepEqual(got, tt.want) || warn != tt.warn {
				t.Errorf("Outcome() = %+v, warning %q; want %+v, warning %q", got, warn, tt.want, tt.warn)
			}
			if isHeld != tt.held || isHeld && held.By != "m2x9" || !isHeld && (err != nil) != tt.end {
				t.Errorf("Outcome()'s error = %v, want held %t, ending %t", err, tt.held, tt.end)
			}
		})
	}
}

// 5.4.6: approve on a run that's neither waiting for the click nor holding
// a plan's offer approves nothing, and says what the run is doing.
func TestApproveInATerminalRefusesARunNotWaiting(t *testing.T) {
	w := newWorld(t)
	w.screen, w.terminals = &screen{cols: 108, rows: 40}, cli.Terminals{Stdin: true, Stdout: true}
	w.start(started(config.VerbApply))

	code, _, stderr := w.terrace("approve", "k7f2")

	if code != 1 || !strings.Contains(stderr, "run k7f2 isn't waiting: it's planning") {
		t.Errorf("terrace approve = %d, %q; want 1 and what the run is doing", code, stderr)
	}
}

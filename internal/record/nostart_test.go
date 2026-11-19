package record_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// laterStart makes run's record one whose start this terrace doesn't know:
// its every line of a type a later terrace might write.
func laterStart(t *testing.T, run *record.Run) *record.Run {
	t.Helper()
	line := `{"type":"RunBegun","time":"2026-11-17T14:00:00Z","payload":{"code":"` + string(run.Code()) + `"}}` + "\n"
	if err := os.WriteFile(eventsFile(run), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stateFile(run)); err != nil {
		t.Fatal(err)
	}
	return run
}

// A record whose start this terrace doesn't know can't be answered or
// cancelled: its refusal is the record's being unreadable, of kind version,
// naming the run.
func TestARecordWithNoStartItKnowsCantBeAnswered(t *testing.T) {
	answers := map[string]func(context.Context, *record.Run) error{
		"Approve": func(ctx context.Context, r *record.Run) error {
			_, err := r.Approve(ctx, q1, seam.ByYou, seam.ViaTerminal)
			return err
		},
		"Reject": func(ctx context.Context, r *record.Run) error {
			_, err := r.Reject(ctx, q1, seam.ByYou, seam.ViaTerminal)
			return err
		},
		"Cancel": func(ctx context.Context, r *record.Run) error {
			_, err := r.Cancel(ctx, seam.ByYou, seam.ViaCancel)
			return err
		},
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			run := laterStart(t, waitingRun(t, openStore(t, newClock()), seam.NeedClick, api))

			err := answer(t.Context(), run)

			refusal, ok := errors.AsType[*record.UnreadableError](err)
			if !ok || refusal.Code != run.Code() || !errors.Is(err, record.ErrNoStart) {
				t.Fatalf("%s() error = %v, want an *UnreadableError naming %s, of no start", name, err, run.Code())
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindVersion {
				t.Errorf("its kind = %q, want version", kind)
			}
		})
	}
}

// A refusal's run names the run whatever its record holds, as reading it
// does.
func TestARefusalNamesARunWithNoStartItKnows(t *testing.T) {
	run := laterStart(t, waitingRun(t, openStore(t, newClock()), seam.NeedClick, api))

	_, _, err := run.Append(t.Context(), seam.NoteAttached{Text: "past it"})

	if refused, ok := errors.AsType[*record.RefusedError](err); !ok || refused.Run.Code != run.Code() {
		t.Errorf("Append() error = %v, want a *RefusedError naming %s", err, run.Code())
	}
}

// 10.2.3: only a cancel comes through terrace cancel.
func TestAnAnswerThroughCancelIsACancel(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)

	_, approved := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaCancel)
	_, rejected := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaCancel)

	if !errors.Is(approved, record.ErrViaCancel) || !errors.Is(rejected, record.ErrViaCancel) {
		t.Errorf("Approve() and Reject() through cancel = %v, %v; want ErrViaCancel", approved, rejected)
	}
	if st, err := run.Cancel(t.Context(), seam.ByAgent, seam.ViaCancel); err != nil || st.State != seam.StateCancelled {
		t.Errorf("Cancel() through cancel = %s, %v; want cancelled", st.State, err)
	}
}

// Stderr is the last lines the run's process wrote to its stderr, verbatim,
// and none where it wrote none.
func TestStderrIsTheLastLinesTheProcessWrote(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	if said, err := run.Stderr(20); err != nil || said != nil {
		t.Fatalf("Stderr() before any = %q, %v; want none", said, err)
	}
	f, err := run.StderrFile()
	if err != nil {
		t.Fatal(err)
	}
	var written []string
	for i := range 30 {
		written = append(written, "line "+strings.Repeat("x", i))
	}
	if _, err := f.WriteString(strings.Join(written, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	said, err := run.Stderr(20)

	if err != nil || strings.Join(said, "\n") != strings.Join(written[10:], "\n") {
		t.Errorf("Stderr(20) = %q, %v; want the last 20 lines", said, err)
	}
}

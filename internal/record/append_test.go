package record_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// refused is the refusal err is, failing the test where err isn't one.
func refused(t *testing.T, err error) *record.RefusedError {
	t.Helper()
	refusal, ok := errors.AsType[*record.RefusedError](err)
	if !ok {
		t.Fatalf("error = %v, want a *RefusedError", err)
	}
	return refusal
}

func TestAppendRefusesWhatOnlyItsCheckRecords(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
	for _, ev := range []seam.Event{apply(api), approved, cancel, seam.SignedIn{User: "acme-prod-delete"}} {
		t.Run(string(ev.Type()), func(t *testing.T) {
			_, _, err := run.Append(ev)

			if got := refused(t, err); got.Event != ev.Type() || got.Run.State != seam.StateWaiting {
				t.Errorf("Append(%s) refused %s on a run %s, want it refused on the waiting run", ev.Type(), got.Event, got.Run.State)
			}
		})
	}
}

func TestAppendRefusesAnEventTheRunsStateDoesntTake(t *testing.T) {
	tests := []struct {
		name    string
		arrange []seam.Event
		event   seam.Event
	}{
		{"a unit's output once the run is done", []seam.Event{finished(seam.StateDone)}, seam.UnitOutput{Unit: api, Line: "late"}},
		{"a question while one waits", []seam.Event{summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)},
			asks(1, seam.NeedClick)},
		{"an apply unasked of a plan that needs the click", []seam.Event{summary(1, 1, seam.NeedClick, api)},
			seam.ApplyStarted{Round: 1}},
		{"a summary of a round the run isn't in", nil, summary(2, 2, seam.NeedClick, api)},
		{"a second close", []seam.Event{finished(seam.StateFailed)}, finished(seam.StateDone)},
		{"a sign-in under way on a run that doesn't ask one", nil, seam.SignInStarted{User: "acme-prod-delete"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startRun(t, openStore(t, newClock()), apply(api))
			appendAll(t, run, tt.arrange...)
			before := count(t, run, tt.event.Type())

			_, _, err := run.Append(tt.event)

			if got := refused(t, err); got.Event != tt.event.Type() {
				t.Errorf("Append(%s) refused %s", tt.event.Type(), got.Event)
			}
			if got := count(t, run, tt.event.Type()); got != before {
				t.Errorf("the record holds %d %s after the refusal, want %d", got, tt.event.Type(), before)
			}
		})
	}
}

func TestAppendIsTheEntryAndTheStateItLeaves(t *testing.T) {
	clk := newClock()
	run := startRun(t, openStore(t, clk), allowed(apply(api)))
	appendAll(t, run, summary(1, 1, seam.NeedNone, api))
	clk.advance(time.Second)

	e, st, err := run.Append(seam.ApplyStarted{Round: 1})

	if err != nil || !e.Time.Equal(clk.Now()) || e.Event != (seam.ApplyStarted{Round: 1}) {
		t.Errorf("Append() = %+v, %v, want ApplyStarted stamped %v", e, err, clk.Now())
	}
	if st.State != seam.StateApplying {
		t.Errorf("Append() left the run %s, want applying", st.State)
	}
}

// 9.3.4: a note goes on any kept run, live or ended, and never replaces an
// earlier one.
func TestNotesGoOnAnyKeptRunAndNeverReplaceOneAnother(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	appendAll(t, run, seam.NoteAttached{Text: "while it plans"}, finished(seam.StateDone), seam.NoteAttached{Text: "once it's done"})

	notes := stateOf(t, run).Notes

	if len(notes) != 2 || notes[0].Text != "while it plans" || notes[1].Text != "once it's done" {
		t.Errorf("Notes = %+v, want both, in order", notes)
	}
}

// Several processes write a run's events: its own, note, an answering
// approve, watch or cancel, and the next command that finds it dead. However
// long the line, none interleaves with another.
func TestConcurrentWritersNeverInterleave(t *testing.T) {
	stateDir := t.TempDir()
	s := openStoreIn(t, stateDir, newClock())
	run := startRun(t, s, apply(api))
	const writers, lines = 3, 10
	var wg sync.WaitGroup
	for w := range writers {
		writer := "goroutine" + strconv.Itoa(w)
		wg.Go(func() {
			for i := range lines {
				if _, _, err := run.Append(outputLine(writer, i)); err != nil {
					t.Errorf("%s: Append() error = %v", writer, err)
					return
				}
			}
		})
	}
	for w := range writers {
		writer := "process" + strconv.Itoa(w)
		cmd := again(t, "append", "-record.dir="+stateDir, "-record.code="+run.Code(),
			"-record.writer="+writer, "-record.lines="+strconv.Itoa(lines))
		wg.Go(func() {
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: %v\n%s", writer, err, out)
			}
		})
	}
	wg.Wait()

	entries, err := run.Entries()
	if err != nil {
		t.Fatalf("Entries() error = %v", err)
	}
	next := map[unit.Path]int{}
	for _, e := range entries[1:] {
		out := e.Event.(seam.UnitOutput)
		if want := outputLine(out.Unit.String(), next[out.Unit]); out != want {
			t.Fatalf("a line of %s reads %.40q…, want its line %d whole", out.Unit, out.Line, next[out.Unit])
		}
		next[out.Unit]++
	}
	if got, want := len(entries)-1, 2*writers*lines; got != want {
		t.Errorf("the record holds %d lines, want %d", got, want)
	}
}

func eventsFile(run *record.Run) string { return filepath.Join(run.Dir(), "events.jsonl") }

func stateFile(run *record.Run) string { return filepath.Join(run.Dir(), "state.jsonl") }

func writeRaw(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

const tornLine = `{"type":"NoteAttached","time":"2026-11-17T14:01:00Z","payl`

func TestALineStillBeingWrittenWaitsForItsNewline(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	writeRaw(t, eventsFile(run), tornLine)

	entries, err := run.Entries()

	if err != nil || len(entries) != 1 {
		t.Errorf("Entries() with a line half written = %d entries, %v, want the start alone", len(entries), err)
	}
}

// A writer that died mid-line leaves it torn. The next append ends it with a
// newline, never cutting it, and readers pass over it.
func TestAnAppendEndsALineAWriterLeftTorn(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	writeRaw(t, eventsFile(run), tornLine)

	appendAll(t, run, seam.NoteAttached{Text: "after the tear"})

	entries, err := run.Entries()
	if err != nil {
		t.Fatalf("Entries() after an append over a torn line error = %v", err)
	}
	if len(entries) != 2 || entries[1].Event != (seam.NoteAttached{Text: "after the tear"}) {
		t.Errorf("Entries() = %v, want the start and the note", entries)
	}
	b, err := os.ReadFile(eventsFile(run))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), tornLine+"\n") {
		t.Error("the torn line is gone from the events file, want it kept, ended with a newline")
	}
}

// A line of an event type a later terrace writes is passed over; a value
// this one doesn't know, in a type it does, is refused.
func TestReadersPassOverAnUnknownTypeAndRefuseAnUnknownValue(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	writeRaw(t, eventsFile(run), `{"type":"RunDeployed","time":"2026-11-17T14:01:00Z","payload":{}}`+"\n")

	if entries, err := run.Entries(); err != nil || len(entries) != 1 {
		t.Errorf("Entries() past an unknown type = %d entries, %v, want the start alone", len(entries), err)
	}

	writeRaw(t, eventsFile(run), `{"type":"Progress","time":"2026-11-17T14:01:00Z","payload":{"phase":"refresh"}}`+"\n")

	if _, err := run.Entries(); !errors.Is(err, seam.ErrUnknownValue) {
		t.Errorf("Entries() over an unknown phase error = %v, want ErrUnknownValue", err)
	}
}

// A reader folds a run from its state file, which holds the events the
// state folds from, not the tools' output; what it reads is what the whole
// events file folds to.
func TestTheStateFileFoldsAsTheEventsDo(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	run := startRun(t, openStoreIn(t, stateDir, clk), apply(database, etl))
	appendAll(t, run, seam.UnitStarted{Unit: database, Phase: seam.PhasePlan, Round: 1},
		seam.UnitOutput{Unit: database, Line: "Refreshing state..."}, summary(1, 2, seam.NeedClick, database),
		asks(1, seam.NeedClick), seam.NoteAttached{Text: "the role change is expected"})
	approve(t, run, q1)
	appendAll(t, run, seam.UnitApplied{Unit: database, Round: 1},
		seam.RoundFinished{Round: 1, Applied: []unit.Path{database}, Waiting: []seam.UnitWait{waits(etl)}},
		progress(2), seam.UnitOutput{Unit: etl, Line: "Refreshing state..."})
	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}

	fresh, err := openStoreIn(t, stateDir, clk).Run(run.Code())
	if err != nil {
		t.Fatal(err)
	}
	got := stateOf(t, fresh)

	if want := record.Fold(entries); !reflect.DeepEqual(got, want) {
		t.Errorf("State() from the state file = %+v, want what the events fold to, %+v", got, want)
	}
	b, err := os.ReadFile(stateFile(run))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "UnitOutput") || strings.Contains(string(b), "Progress") {
		t.Errorf("the state file holds output or progress:\n%s", b)
	}
}

// The state file is written before the event it adds. Where the events file
// never caught up with it, as when a writer died between the two, readers
// read the events, and the next writer writes the state file again.
func TestAStateFileAheadOfItsEventsIsReadPast(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	run := waitingRun(t, openStoreIn(t, stateDir, clk), seam.NeedClick, api)
	b, err := os.ReadFile(stateFile(run))
	if err != nil {
		t.Fatal(err)
	}
	_, events, _ := strings.Cut(string(b), "\n")
	line, err := seam.MarshalEntry(seam.Entry{Time: epoch, Event: approved})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile(run), []byte(`{"end":1000000}`+"\n"+events+string(line)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := func() *record.Run {
		r, err := openStoreIn(t, stateDir, clk).Run(run.Code())
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	if got := stateOf(t, fresh()); got.State != seam.StateWaiting || got.Answer != nil {
		t.Errorf("State() past a state file ahead of its events = %s answered %+v, want waiting, unanswered", got.State, got.Answer)
	}
	if _, _, err := fresh().Append(seam.NoteAttached{Text: "after the crash"}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(t, fresh()); got.State != seam.StateWaiting || got.Answer != nil || len(got.Notes) != 1 {
		t.Errorf("State() after the next write = %s answered %+v, notes %v, want waiting, unanswered, the note in",
			got.State, got.Answer, got.Notes)
	}
}

func TestAMissingStateFileIsWrittenAgainFromTheEvents(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	run := waitingRun(t, openStoreIn(t, stateDir, clk), seam.NeedClick, api)
	if err := os.Remove(stateFile(run)); err != nil {
		t.Fatal(err)
	}
	fresh, err := openStoreIn(t, stateDir, clk).Run(run.Code())
	if err != nil {
		t.Fatal(err)
	}

	if got := stateOf(t, fresh).State; got != seam.StateWaiting {
		t.Errorf("State() with no state file = %s, want waiting", got)
	}
	approve(t, fresh, q1)
	if _, err := os.Stat(stateFile(run)); err != nil {
		t.Errorf("the state file after the next write: %v, want it written again", err)
	}
}

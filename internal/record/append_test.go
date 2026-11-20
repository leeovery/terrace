package record_test

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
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
			_, _, err := run.Append(t.Context(), ev)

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
		{"a unit's apply while the run plans", nil, seam.UnitApplied{Unit: api, Round: 1}},
		{"a unit started to apply while the run plans", nil, seam.UnitStarted{Unit: api, Phase: seam.PhaseApply, Round: 1}},
		{"a unit started in a round the run isn't in", nil, seam.UnitStarted{Unit: api, Phase: seam.PhasePlan, Round: 2}},
		{"a unit's plan of a round the run isn't in", nil, seam.UnitPlanned{Unit: api, Round: 2}},
		{"a unit's failure in a round the run isn't in", nil, seam.UnitFailed{Unit: api, Phase: seam.PhasePlan, Round: 2}},
		{"a unit skipped in a round the run isn't in", nil, seam.UnitSkipped{Unit: api, Round: 2, Needs: database}},
		{"progress in a round the run isn't in", nil, progress(2)},
		{"a unit's apply in a round the run isn't in", []seam.Event{summary(1, 1, seam.NeedNone, api), seam.ApplyStarted{Round: 1}},
			seam.UnitApplied{Unit: api, Round: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startRun(t, openStore(t, newClock()), apply(api))
			appendAll(t, run, tt.arrange...)
			before := count(t, run, tt.event.Type())

			_, _, err := run.Append(t.Context(), tt.event)

			if got := refused(t, err); got.Event != tt.event.Type() {
				t.Errorf("Append(%s) refused %s", tt.event.Type(), got.Event)
			}
			if got := count(t, run, tt.event.Type()); got != before {
				t.Errorf("the record holds %d %s after the refusal, want %d", got, tt.event.Type(), before)
			}
		})
	}
}

// Once a cancel has landed, the run's process closes it cancelled alone:
// done, failed, and the failed close saying what the run was doing, which
// the record writes itself once the process has gone, are refused.
func TestAppendRefusesAnyCloseButCancelledOnceACancelHasLanded(t *testing.T) {
	for _, close := range []seam.RunFinished{
		finished(seam.StateDone),
		finished(seam.StateFailed),
		{End: seam.StateFailed, Round: 1, Rounds: 1, StoppedWhile: seam.StateApplying},
	} {
		t.Run(string(close.End)+" "+string(close.StoppedWhile), func(t *testing.T) {
			run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
			approve(t, run, q1)
			if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}

			_, _, err := run.Append(t.Context(), close)

			if got := refused(t, err); got.Run.State != seam.StateCancelling || got.Run.Finished != nil {
				t.Errorf("Append(%+v) refused on a run %s, closed %+v, want it refused on the cancelling run", close, got.Run.State, got.Run.Finished)
			}
		})
	}
}

func TestAppendIsTheEntryAndTheStateItLeaves(t *testing.T) {
	clk := newClock()
	run := startRun(t, openStore(t, clk), allowed(apply(api)))
	clk.advance(time.Second)

	e, st, err := run.Append(t.Context(), seam.ApplyStarted{Round: 1})

	if err != nil || !e.Time.Equal(clk.Now()) || e.Event != (seam.ApplyStarted{Round: 1}) {
		t.Errorf("Append() = %+v, %v, want ApplyStarted stamped %v", e, err, clk.Now())
	}
	if st.State != seam.StateApplying {
		t.Errorf("Append() left the run %s, want applying", st.State)
	}
}

// What crosses the API is copied, but for the Summary, which is read only:
// a caller that changes what it passed in, or the rest of the state it was
// handed, changes nothing the run holds, and every state shares the one
// Summary, however large.
func TestTheStateHandedOutSharesNothingButItsSummary(t *testing.T) {
	start := apply(api)
	run := startRun(t, openStore(t, newClock()), start)
	plan := summary(1, 1, seam.NeedClick, api)
	_, st, err := run.Append(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.NoteAttached{Text: "the role change is expected"})

	start.Units[0].Path = etl
	plan.Units[0].Changes[0].Address = "aws_s3_bucket.logs"
	st.Units[0].Path = stream
	_, handed, err := run.Append(t.Context(), seam.NoteAttached{Text: "and again"})
	if err != nil {
		t.Fatal(err)
	}
	handed.Notes[0].Text = "changed"
	_, got, err := run.Append(t.Context(), asks(1, seam.NeedClick))
	if err != nil {
		t.Fatal(err)
	}

	if got.Units[0].Path != api || got.Summary.Units[0].Changes[0].Address != "aws_iam_role.deploy" ||
		got.Notes[0].Text != "the role change is expected" {
		t.Errorf("the run's state after its caller changed what crossed = %+v, want it as recorded", got)
	}
	if got.Summary != st.Summary || got.Summary != handed.Summary {
		t.Error("the states handed out hold Summaries of their own, want them to share the run's")
	}
}

// Write records as Append does, without handing back the state.
func TestWriteRecordsAsAppendDoes(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))

	e, err := run.Write(t.Context(), seam.UnitOutput{Unit: api, Line: "Refreshing state..."})

	if err != nil || e.Event != (seam.UnitOutput{Unit: api, Line: "Refreshing state..."}) || count(t, run, seam.TypeUnitOutput) != 1 {
		t.Errorf("Write() = %+v, %v, want the line recorded", e, err)
	}
	if _, err := run.Write(t.Context(), cancel); err == nil {
		t.Error("Write() of a cancel error = nil, want it refused, as Append refuses it")
	}
}

// The writer folds what it wrote as every reader reads it back: times in
// UTC with no monotonic reading, which stops while a Mac sleeps, so its
// own handle tells a lapsed plan as every reader does (4.4.5).
func TestTheWritersStateIsWhatItsReadersFold(t *testing.T) {
	stateDir := t.TempDir()
	run := startRun(t, openStoreIn(t, stateDir, newClock()), apply(api))
	plan := summary(1, 1, seam.NeedClick, api)
	plan.ExpiresAt = time.Now().Add(time.Hour)

	_, st, err := run.Append(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}

	if want := stateOf(t, reopened(t, stateDir, run)); !reflect.DeepEqual(st, want) {
		t.Errorf("the writer's state = %+v, want what a reader folds, %+v", st, want)
	}
	if st.ExpiresAt.Location() != time.UTC || st.ExpiresAt != st.ExpiresAt.Round(0) {
		t.Errorf("the writer's expiry = %v, want it in UTC with no monotonic reading", st.ExpiresAt)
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
				if _, _, err := run.Append(t.Context(), outputLine(writer, i)); err != nil {
					t.Errorf("%s: Append() error = %v", writer, err)
					return
				}
			}
		})
	}
	for w := range writers {
		writer := "process" + strconv.Itoa(w)
		cmd := again(t, "append", "-record.dir="+stateDir, "-record.code="+string(run.Code()),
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

// limitFileSize stops this process writing a file past size bytes, as a
// full disk would. The limit is the whole process's, so only a helper
// process sets it: in the tests' own, the test binary's log would fail
// its writes too. APFS checks a write against the descriptor's offset,
// not the end an O_APPEND write lands at: from an offset of 0, a write
// longer than size writes size bytes at the end, then fails, and a
// truncate to size goes through.
func limitFileSize(t *testing.T, size int64) {
	t.Helper()
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	limit.Cur = uint64(size)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
}

// appendPastTheLimit appends to a run, past a file size limit set at its
// events file's size, and says whether the append failed.
func appendPastTheLimit(t *testing.T) {
	t.Helper()
	run := helperRun(t)
	before := eventsSize(t, run)
	limitFileSize(t, before)
	if _, _, err := run.Append(t.Context(), seam.NoteAttached{Text: strings.Repeat("past the disk's end ", int(before))}); err != nil {
		fmt.Println("failed")
		return
	}
	fmt.Println("written")
}

// A write that fails part way is cut back off, so the record holds no part
// of a line its caller was told failed, and the next line is whole. The
// write runs in another process, which a file size limit stops part way.
func TestAWriteThatFailsPartWayLeavesNoPartOfItsLine(t *testing.T) {
	stateDir := t.TempDir()
	run := startRun(t, openStoreIn(t, stateDir, newClock()), apply(api))
	before := eventsSize(t, run)

	out, err := again(t, "limit", "-record.dir="+stateDir, "-record.code="+string(run.Code())).CombinedOutput()

	if err != nil || said(out) != "failed" {
		t.Fatalf("Append() past the file size limit said %q, %v, want it to fail\n%s", said(out), err, out)
	}
	if got := eventsSize(t, run); got != before {
		t.Errorf("the events file after the failed write is %d bytes, want %d, as before it", got, before)
	}
	appendAll(t, run, seam.NoteAttached{Text: "after"})
	if st := stateOf(t, run); st.Unreadable != nil || len(st.Notes) != 1 || st.Notes[0].Text != "after" {
		t.Errorf("State() after = notes %+v, unreadable %v, want the later note alone", st.Notes, st.Unreadable)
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

// A line of an event type a later terrace writes is passed over, as is a
// value this one doesn't know in a type the state doesn't fold from, so a
// later terrace's Progress never stops a view; a value it doesn't know in a
// type the state folds from is refused.
func TestReadersPassOverWhatLeavesTheStateAndRefuseWhatChangesIt(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	writeRaw(t, eventsFile(run), `{"type":"RunDeployed","time":"2026-11-17T14:01:00Z","payload":{}}`+"\n")
	writeRaw(t, eventsFile(run), `{"type":"Progress","time":"2026-11-17T14:01:00Z","payload":{"phase":"refresh"}}`+"\n")

	if entries, err := run.Entries(); err != nil || len(entries) != 1 {
		t.Errorf("Entries() past an unknown type and an unknown phase = %d entries, %v, want the start alone", len(entries), err)
	}
	if st := stateOf(t, run); st.Unreadable != nil {
		t.Errorf("State() past them is unreadable for %v, want it read whole", st.Unreadable)
	}

	writeRaw(t, eventsFile(run), `{"type":"CancelRequested","time":"2026-11-17T14:01:00Z","payload":{"by":"someone","via":"terminal"}}`+"\n")

	_, err := run.Entries()
	_, unreadable := errors.AsType[*record.UnreadableError](err)
	if kind, _ := errkind.Of(err); !unreadable || !errors.Is(err, seam.ErrUnknownValue) || kind != errkind.KindVersion {
		t.Errorf("Entries() over a cancel by someone unknown error = %v, kind %q, want it unreadable for ErrUnknownValue, kind version", err, kind)
	}
}

// A reader that needs none of a type's events passes over them by the type
// that leads each line, undecoded: a line it would refuse, decoded, stops
// it no more than one it could read.
func TestEntriesPassOverTheTypesSkipped(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	appendAll(t, run, outputLine("api", 0))
	appendAll(t, run, seam.NoteAttached{Text: "read"})
	writeRaw(t, eventsFile(run), `{"type":"CancelRequested","time":"2026-11-17T14:01:00Z","payload":{"by":"someone","via":"terminal"}}`+"\n")

	entries, err := run.Entries(seam.TypeUnitOutput, seam.TypeCancelRequested)

	if err != nil || len(entries) != 2 || entries[1].Event.Type() != seam.TypeNoteAttached {
		t.Errorf("Entries(UnitOutput, CancelRequested) = %v, %v; want the start and the note", entries, err)
	}
	if _, err := run.Entries(seam.TypeUnitOutput); !errors.Is(err, seam.ErrUnknownValue) {
		t.Errorf("Entries(UnitOutput) = %v, want the cancel by someone unknown refused", err)
	}
}

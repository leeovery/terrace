package record_test

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

func TestAppendRefusesAStartAndTheAnswers(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
	for _, ev := range []seam.Event{apply(api), approved, cancel} {
		t.Run(string(ev.Type()), func(t *testing.T) {
			if _, err := run.Append(ev); err == nil {
				t.Errorf("Append(%s) error = nil, want it refused", ev.Type())
			}
			if got := stateOf(t, run).State; got != seam.StateWaiting {
				t.Errorf("the run after a refused Append(%s) is %s, want waiting", ev.Type(), got)
			}
		})
	}
}

func TestAppendStampsTheEventWithTheClock(t *testing.T) {
	clk := newClock()
	run := startRun(t, openStore(t, clk), apply(api))
	clk.advance(time.Second)

	e, err := run.Append(seam.NoteAttached{Text: "checked"})

	if err != nil || !e.Time.Equal(clk.Now()) {
		t.Errorf("Append() = %v, %v, want it stamped %v", e.Time, err, clk.Now())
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
				if _, err := run.Append(outputLine(writer, i)); err != nil {
					t.Errorf("%s: Append() error = %v", writer, err)
					return
				}
			}
		})
	}
	for w := range writers {
		writer := "process" + strconv.Itoa(w)
		wg.Go(func() {
			cmd := again(t, "append", "-record.dir="+stateDir, "-record.code="+run.Code(),
				"-record.writer="+writer, "-record.lines="+strconv.Itoa(lines))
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

func TestALineStillBeingWrittenWaitsForItsNewline(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	writeRaw(t, eventsFile(run), `{"type":"NoteAttached","time":"2026-11-17T14:01:00Z","payl`)

	entries, err := run.Entries()

	if err != nil || len(entries) != 1 {
		t.Errorf("Entries() with a line half written = %d entries, %v, want the start alone", len(entries), err)
	}
}

func TestAnAppendCutsALineAWriterLeftTorn(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	writeRaw(t, eventsFile(run), `{"type":"NoteAttached","time":"2026-11-17T14:01:00Z","payl`)

	appendAll(t, run, seam.NoteAttached{Text: "after the tear"})

	entries, err := run.Entries()
	if err != nil {
		t.Fatalf("Entries() after an append over a torn line error = %v", err)
	}
	if len(entries) != 2 || entries[1].Event != (seam.NoteAttached{Text: "after the tear"}) {
		t.Errorf("Entries() = %v, want the start and the note, the torn line gone", entries)
	}
}

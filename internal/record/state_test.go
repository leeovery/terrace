package record_test

import (
	"encoding/json/v2"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// checkpoint is a run's state file, read as its header and its lines, each
// with its newline.
type checkpoint struct {
	V     int     `json:"v"`
	End   int64   `json:"end"`
	At    []int64 `json:"at"`
	lines []string
}

// version is the state file's format this terrace writes.
const version = 2

func readCheckpoint(t *testing.T, run *record.Run) checkpoint {
	t.Helper()
	b, err := os.ReadFile(stateFile(run))
	if err != nil {
		t.Fatal(err)
	}
	head, rest, _ := strings.Cut(string(b), "\n")
	var c checkpoint
	if err := json.Unmarshal([]byte(head), &c); err != nil {
		t.Fatalf("the state file's header %q: %v", head, err)
	}
	c.lines = strings.SplitAfter(rest, "\n")
	c.lines = c.lines[:len(c.lines)-1]
	return c
}

func (c checkpoint) String() string {
	head, err := json.Marshal(struct {
		V   int     `json:"v"`
		End int64   `json:"end"`
		At  []int64 `json:"at"`
	}{c.V, c.End, c.At})
	if err != nil {
		panic(err)
	}
	return string(head) + "\n" + strings.Join(c.lines, "")
}

func writeCheckpoint(t *testing.T, run *record.Run, text string) {
	t.Helper()
	if err := os.WriteFile(stateFile(run), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func eventsSize(t *testing.T, run *record.Run) int64 {
	t.Helper()
	info, err := os.Stat(eventsFile(run))
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func line(t *testing.T, ev seam.Event) string {
	t.Helper()
	b, _, err := seam.EncodeEntry(seam.Entry{Time: epoch, Event: ev})
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// reopened is run as a fresh handle on a fresh store reads it: from its
// state file, not from what the test's handle last read.
func reopened(t *testing.T, stateDir string, run *record.Run) *record.Run {
	t.Helper()
	r, err := openStoreIn(t, stateDir, newClock()).Run(run.Code())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// folded is what the run's events fold to, whole.
func folded(t *testing.T, run *record.Run) record.RunState {
	t.Helper()
	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}
	return record.Fold(entries)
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
	appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: database, Round: 1},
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

// A state file that names an event the events file doesn't hold where it
// says, as one written ahead of its event would, is never trusted, however
// far the events file grows past it: the cancel it holds never lands, and a
// real one still can.
func TestAStateFileNamingAnEventTheEventsLackIsReadPast(t *testing.T) {
	stateDir := t.TempDir()
	run := waitingRun(t, openStoreIn(t, stateDir, newClock()), seam.NeedClick, api)
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1})
	c := readCheckpoint(t, run)
	phantom := line(t, cancel)
	c.At, c.End = append(c.At, eventsSize(t, run)), eventsSize(t, run)+int64(len(phantom))
	c.lines = append(c.lines, phantom)
	writeCheckpoint(t, run, c.String())

	appendAll(t, run, seam.UnitStarted{Unit: api, Phase: seam.PhaseApply, Round: 1},
		seam.UnitOutput{Unit: api, Line: "aws_iam_role.deploy: Modifying..."},
		seam.UnitOutput{Unit: api, Line: "aws_iam_role.deploy: Modifications complete"})
	if eventsSize(t, run) <= c.End {
		t.Fatal("the events file never grew past the phantom's end")
	}

	if got := stateOf(t, reopened(t, stateDir, run)); got.State != seam.StateApplying || got.Cancel != nil {
		t.Errorf("State() past a phantom cancel = %s, cancel %+v, want applying, never cancelled", got.State, got.Cancel)
	}
	st, err := reopened(t, stateDir, run).Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)
	if err != nil || st.State != seam.StateCancelling {
		t.Errorf("Cancel() after = %s, %v, want it to land, cancelling", st.State, err)
	}
}

// A checkpoint lost in a crash, its rename never on disk, leaves the state
// file behind the events: a reader reads on from it, and sees the approval
// it lacks, which won.
func TestAStateFileBehindItsEventsIsReadOnFrom(t *testing.T) {
	stateDir := t.TempDir()
	run := waitingRun(t, openStoreIn(t, stateDir, newClock()), seam.NeedClick, api)
	before := readCheckpoint(t, run)
	approve(t, run, q1)
	appendAll(t, run, seam.UnitOutput{Unit: api, Line: "aws_iam_role.deploy: Modifying..."})
	writeCheckpoint(t, run, before.String())

	if got, want := stateOf(t, reopened(t, stateDir, run)), folded(t, run); !reflect.DeepEqual(got, want) {
		t.Errorf("State() from a checkpoint behind its events = %+v, want what the events fold to, %+v", got, want)
	}
	_, err := reopened(t, stateDir, run).Approve(t.Context(), q1, seam.ByAgent, seam.ViaApprove)
	if refusal := notWaiting(t, err); refusal.Run.State != seam.StateApplying || refusal.Answered == nil {
		t.Errorf("a second Approve() refused a run %s, answered %+v, want applying, approved", refusal.Run.State, refusal.Answered)
	}
}

// A state file this terrace can't trust is a cache it does without: a
// reader folds the events file whole, never failing, and the next process
// to take the run's lock writes the state file again, whatever it goes on
// to do.
func TestAStateFileThisTerraceCantTrustIsReadPast(t *testing.T) {
	tests := []struct {
		name   string
		forged func(t *testing.T, c checkpoint) string
	}{
		{"from another version, whose lines this terrace would misread", func(_ *testing.T, c checkpoint) string {
			c.V = 1
			c.lines, c.At = append(c.lines[:1:1], c.lines[2:]...), append(c.At[:1:1], c.At[2:]...)
			return c.String()
		}},
		{"whose last line the events file doesn't hold where it says", func(t *testing.T, c checkpoint) string {
			t.Helper()
			later := asks(1, seam.NeedClick)
			later.ExpiresAt = later.ExpiresAt.Add(time.Hour)
			c.lines[len(c.lines)-1] = line(t, later)
			return c.String()
		}},
		{"whose earlier line was changed, keeping its length", func(t *testing.T, c checkpoint) string {
			t.Helper()
			later := summary(1, 1, seam.NeedClick, api)
			later.ExpiresAt = later.ExpiresAt.Add(time.Hour)
			if c.lines[1] = line(t, later); len(c.lines[1]) != len(line(t, summary(1, 1, seam.NeedClick, api))) {
				t.Fatal("the changed summary's line is another length")
			}
			return c.String()
		}},
		{"whose lines are out of order", func(_ *testing.T, c checkpoint) string {
			c.At[1], c.At[2] = c.At[2], c.At[1]
			c.lines[1], c.lines[2] = c.lines[2], c.lines[1]
			return c.String()
		}},
		{"empty", func(*testing.T, checkpoint) string { return "" }},
		{"not JSON", func(*testing.T, checkpoint) string { return "not a checkpoint\n" }},
		{"a header alone", func(_ *testing.T, c checkpoint) string {
			c.lines = nil
			return c.String()
		}},
		{"cut short", func(_ *testing.T, c checkpoint) string {
			s := c.String()
			return s[:len(s)-10]
		}},
		{"holding output", func(t *testing.T, c checkpoint) string {
			t.Helper()
			c.lines = append(c.lines[:1:1], append([]string{line(t, seam.UnitOutput{Unit: api, Line: "Refreshing state..."})},
				c.lines[1:]...)...)
			return c.String()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateDir := t.TempDir()
			run := waitingRun(t, openStoreIn(t, stateDir, newClock()), seam.NeedClick, api)
			writeCheckpoint(t, run, tt.forged(t, readCheckpoint(t, run)))

			if got, want := stateOf(t, reopened(t, stateDir, run)), folded(t, run); !reflect.DeepEqual(got, want) {
				t.Errorf("State() = %+v, want what the events fold to, %+v", got, want)
			}

			_, err := reopened(t, stateDir, run).Approve(t.Context(), q2, seam.ByYou, seam.ViaTerminal)
			if refusal := notWaiting(t, err); refusal.Run.State != seam.StateWaiting {
				t.Errorf("Approve() of a question never asked refused a run %s, want it waiting", refusal.Run.State)
			}

			events, err := os.ReadFile(eventsFile(run))
			if err != nil {
				t.Fatal(err)
			}
			c := readCheckpoint(t, run)
			if c.V != version || c.End != int64(len(events)) || strings.Join(c.lines, "") != string(events) {
				t.Errorf("the state file after the run's lock was taken = v%d to %d holding\n%s\nwant v%d to %d holding the events' lines,\n%s",
					c.V, c.End, strings.Join(c.lines, ""), version, len(events), events)
			}
		})
	}
}

// A checkpoint the events file bears out is trusted: a reader folds its lines
// and reads on from its end, never before it, so a line planted between its
// last line and its end, which a whole fold would fold, isn't read.
func TestAFreshCheckpointIsReadOnFromItsEnd(t *testing.T) {
	stateDir := t.TempDir()
	run := waitingRun(t, openStoreIn(t, stateDir, newClock()), seam.NeedClick, api)
	c := readCheckpoint(t, run)
	writeRaw(t, eventsFile(run), line(t, seam.NoteAttached{Text: "planted"}))
	c.End = eventsSize(t, run)
	writeCheckpoint(t, run, c.String())

	if got := stateOf(t, reopened(t, stateDir, run)); len(got.Notes) != 0 || len(folded(t, run).Notes) != 1 {
		t.Errorf("State() from a checkpoint past a planted note = notes %+v, want none: it reads on from the checkpoint's end", got.Notes)
	}
}

// A checkpoint whose end isn't a line's end in the events file, past its
// end or within a line, isn't trusted: a reader folds the events file
// whole.
func TestACheckpointWhoseEndIsntALinesEndIsntTrusted(t *testing.T) {
	tests := []struct {
		name string
		end  func(note, size int64) int64
	}{
		{"past the events' end", func(_, size int64) int64 { return size + 10 }},
		{"within a line", func(note, size int64) int64 { return note + (size-note)/2 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateDir := t.TempDir()
			run := waitingRun(t, openStoreIn(t, stateDir, newClock()), seam.NeedClick, api)
			c := readCheckpoint(t, run)
			note := eventsSize(t, run)
			writeRaw(t, eventsFile(run), line(t, seam.NoteAttached{Text: "after the checkpoint"}))
			c.End = tt.end(note, eventsSize(t, run))
			writeCheckpoint(t, run, c.String())

			if got, want := stateOf(t, reopened(t, stateDir, run)), folded(t, run); !reflect.DeepEqual(got, want) || len(got.Notes) != 1 {
				t.Errorf("State() = %+v, want what the events fold to, the note in, %+v", got, want)
			}
		})
	}
}

// The state file keeps every line it can't tell leaves the state as it was:
// an event of a type this terrace doesn't know is kept, as a later terrace
// may fold from it.
func TestTheStateFileKeepsEventsOfTypesItDoesntKnow(t *testing.T) {
	stateDir := t.TempDir()
	run := startRun(t, openStoreIn(t, stateDir, newClock()), apply(api))
	later := `{"type":"RunDeployed","time":"2026-11-17T14:01:00Z","payload":{"to":"acme-prod"}}` + "\n"
	writeRaw(t, eventsFile(run), later)

	appendAll(t, reopened(t, stateDir, run), seam.NoteAttached{Text: "after"})

	if c := readCheckpoint(t, run); !strings.Contains(strings.Join(c.lines, ""), later) {
		t.Errorf("the state file holds %q, want the unknown event's line kept as it was", c.lines)
	}
}

// The checkpoint moves on past the tools' output once a long tail of it has
// built up, so a reader reads on through little of it, and the state file
// still holds none of it.
func TestTheCheckpointMovesOnPastLongOutput(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	for i := range 48 {
		appendAll(t, run, outputLine(api.String(), i))
	}

	c := readCheckpoint(t, run)

	if size := eventsSize(t, run); size < 3<<20 || size-c.End >= 1<<20 {
		t.Errorf("the checkpoint reaches %d of %d bytes, want it within a MiB of the end", c.End, size)
	}
	if len(c.lines) != 1 {
		t.Errorf("the state file holds %d lines, want the start alone", len(c.lines))
	}
}

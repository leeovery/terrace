package record_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// unreadable makes run's record one this terrace can't read past its start,
// as a later terrace's line in it would: a cancel by someone it doesn't
// know.
func unreadable(t *testing.T, run *record.Run) *record.Run {
	t.Helper()
	writeRaw(t, eventsFile(run), `{"type":"CancelRequested","time":"2026-11-17T14:05:00Z","payload":{"by":"someone","via":"terminal"}}`+"\n")
	return run
}

// unreadableStart makes run's record one this terrace can't read at all: its
// start names a verb it doesn't know.
func unreadableStart(t *testing.T, run *record.Run) *record.Run {
	t.Helper()
	b, err := os.ReadFile(eventsFile(run))
	if err != nil {
		t.Fatal(err)
	}
	later := strings.Replace(string(b), `"verb":"apply"`, `"verb":"deploy"`, 1)
	if later == string(b) {
		t.Fatal("the run's start names no apply")
	}
	if err := os.WriteFile(eventsFile(run), []byte(later), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stateFile(run)); err != nil {
		t.Fatal(err)
	}
	return run
}

// A run whose record can't be read whole is listed as far as it can be read,
// saying why, and stops no list.
func TestAnUnreadableRunIsListedAsFarAsItCanBeRead(t *testing.T) {
	s := openStore(t, newClock())
	other := startRun(t, s, apply(etl))
	run := unreadable(t, startRun(t, s, apply(api)))

	runs, err := s.List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	byCode := map[seam.Code]record.RunState{}
	for _, r := range runs {
		byCode[r.Code] = r
	}
	got, ok := byCode[run.Code()]
	if !ok || !errors.Is(got.Unreadable, seam.ErrUnknownValue) || got.State != seam.StatePlanning ||
		got.Verb != config.VerbApply || !slices.Equal(got.UnitPaths(), []unit.Path{api}) {
		t.Errorf("List() has %s as %+v, want it unreadable for its unknown value, a planning apply of api", run.Code(), got)
	}
	if mine := byCode[other.Code()]; mine.Unreadable != nil || mine.State != seam.StatePlanning {
		t.Errorf("List() has %s as %s, unreadable %v, want it read whole", other.Code(), mine.State, mine.Unreadable)
	}
}

// held starts an apply of api on s, its lease held until the test ends.
func held(t *testing.T, s *record.Store) *record.Run {
	t.Helper()
	return startRun(t, s, apply(api))
}

// asUser skips the test under root, which opens a file whatever its mode.
func asUser(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root opens a file whatever its mode")
	}
}

// sealed makes run's events file one this terrace can't open, as one
// `sudo terrace` wrote might be.
func sealed(t *testing.T, run *record.Run) *record.Run {
	t.Helper()
	asUser(t)
	if err := os.Chmod(eventsFile(run), 0); err != nil {
		t.Fatal(err)
	}
	return run
}

// unprobeable makes run's lease one this terrace can't probe.
func unprobeable(t *testing.T, run *record.Run) *record.Run {
	t.Helper()
	asUser(t)
	if err := os.Chmod(filepath.Join(run.Dir(), "live.lock"), 0); err != nil {
		t.Fatal(err)
	}
	return run
}

// An unreadable run holds its units, as far as its start says them, while
// its lease is held or can't be probed, a plan's of them included, as it
// may be changing them; where even its start can't be read, as where its
// events can't be opened, it holds every unit against an apply or destroy.
func TestAnUnreadableRunHoldsItsUnitsWhileItsLeaseIsHeld(t *testing.T) {
	tests := []struct {
		name  string
		lease func(*testing.T, *record.Store) *record.Run
		spoil func(*testing.T, *record.Run) *record.Run
		verb  config.Verb
		units []unit.Path
	}{
		{"an apply of its units, its lease held", held, unreadable, config.VerbApply, []unit.Path{api}},
		{"a plan of its units, its lease held", held, unreadable, config.VerbPlan, []unit.Path{api}},
		{"an apply of its units, its lease unprobeable", deadRun, unprobeable, config.VerbApply, []unit.Path{api}},
		{"an apply of its units, its record unreadable, its lease unprobeable", deadRun,
			func(t *testing.T, run *record.Run) *record.Run {
				t.Helper()
				return unprobeable(t, unreadable(t, run))
			},
			config.VerbApply, []unit.Path{api}},
		{"an apply of any unit, its start unreadable, its lease held", held, unreadableStart, config.VerbApply, []unit.Path{etl}},
		{"a destroy of any unit, its start unreadable, its lease held", held, unreadableStart, config.VerbDestroy, []unit.Path{stream}},
		{"an apply of any unit, its events unopenable, its lease held", held, sealed, config.VerbApply, []unit.Path{etl}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, newClock())
			run := tt.spoil(t, tt.lease(t, s))

			_, _, err := s.Start(t.Context(), started(tt.verb, tt.units...), record.Facts{})

			overlap, ok := errors.AsType[*record.OverlapError](err)
			if !ok || overlap.Run.Code != run.Code() || overlap.Run.Unreadable == nil {
				t.Errorf("Start(%s %v) error = %v, want an overlap naming the unreadable %s", tt.verb, tt.units, err, run.Code())
			}
		})
	}
}

// An unreadable run holds nothing more: not units its start doesn't name,
// none against a plan where its start can't be read, and none once its
// lease is free.
func TestAnUnreadableRunHoldsNothingMore(t *testing.T) {
	tests := []struct {
		name  string
		lease func(*testing.T, *record.Store) *record.Run
		spoil func(*testing.T, *record.Run) *record.Run
		verb  config.Verb
		units []unit.Path
	}{
		{"an apply of other units, its lease held", held, unreadable, config.VerbApply, []unit.Path{etl}},
		{"an apply of its units, its lease free", deadRun, unreadable, config.VerbApply, []unit.Path{api}},
		{"a plan, its start unreadable, its lease held", held, unreadableStart, config.VerbPlan, []unit.Path{api}},
		{"an apply of its units, its start unreadable, its lease free", deadRun, unreadableStart, config.VerbApply, []unit.Path{api}},
		{"a plan, its events unopenable, its lease held", held, sealed, config.VerbPlan, []unit.Path{api}},
		{"an apply of its units, its events unopenable, its lease free", deadRun, sealed, config.VerbApply, []unit.Path{api}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, newClock())
			run := tt.spoil(t, tt.lease(t, s))

			mine, lease, err := s.Start(t.Context(), started(tt.verb, tt.units...), record.Facts{})
			if err != nil {
				t.Fatalf("Start(%s %v) error = %v, want it to start", tt.verb, tt.units, err)
			}
			_ = lease.Close()

			if mine.Code() == run.Code() {
				t.Errorf("Start() reused the unreadable run's code")
			}
		})
	}
}

// A run whose events this terrace can't open is listed, saying why, and
// stops no list, start or offer while its lease is free.
func TestARunWhoseEventsCantBeOpenedStopsNothing(t *testing.T) {
	s := openStore(t, newClock())
	run := sealed(t, deadRun(t, s))
	offer := offeredPlan(t, s, api)

	runs, err := s.List(t.Context())

	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if i := slices.IndexFunc(runs, func(r record.RunState) bool { return r.Code == run.Code() }); i < 0 || !errors.Is(runs[i].Unreadable, os.ErrPermission) {
		t.Errorf("List() = %+v, want %s unreadable for its events' mode", runs, run.Code())
	}
	if st := approve(t, offer, q1); st.State != seam.StateApplying {
		t.Errorf("Approve() of the offer = %s, want applying", st.State)
	}
}

// A plan's offer is taken past a run that can't be read, as a start is.
func TestAnOfferIsTakenPastAnUnreadableRun(t *testing.T) {
	s := openStore(t, newClock())
	unreadable(t, deadRun(t, s))
	offer := offeredPlan(t, s, etl)

	if st := approve(t, offer, q1); st.State != seam.StateApplying {
		t.Errorf("Approve() of the offer = %s, want applying", st.State)
	}
}

// An unreadable run can't be answered, cancelled or written to here: each
// fails naming it, and its record is left as it was.
func TestAnUnreadableRunCantBeAnsweredOrWrittenTo(t *testing.T) {
	writes := map[string]func(context.Context, *record.Run) error{
		"Approve": func(ctx context.Context, r *record.Run) error {
			_, err := r.Approve(ctx, q1, seam.ByYou, seam.ViaTerminal)
			return err
		},
		"Reject": func(ctx context.Context, r *record.Run) error {
			_, err := r.Reject(ctx, q1, seam.ByYou, seam.ViaTerminal)
			return err
		},
		"Cancel": func(ctx context.Context, r *record.Run) error {
			_, err := r.Cancel(ctx, seam.ByYou, seam.ViaTerminal)
			return err
		},
		"Append": func(ctx context.Context, r *record.Run) error {
			_, _, err := r.Append(ctx, seam.NoteAttached{Text: "past it"})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			stateDir := t.TempDir()
			run := unreadable(t, waitingRun(t, openStoreIn(t, stateDir, newClock()), seam.NeedClick, api))
			before, err := os.ReadFile(eventsFile(run))
			if err != nil {
				t.Fatal(err)
			}

			err = write(t.Context(), reopened(t, stateDir, run))

			refusal, ok := errors.AsType[*record.UnreadableError](err)
			if !ok || refusal.Code != run.Code() || !errors.Is(err, seam.ErrUnknownValue) {
				t.Fatalf("%s() error = %v, want an *UnreadableError naming %s", name, err, run.Code())
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindVersion {
				t.Errorf("its kind = %q, want version", kind)
			}
			if after, _ := os.ReadFile(eventsFile(run)); string(after) != string(before) {
				t.Errorf("the record after %s() changed, want it as it was", name)
			}
		})
	}
}

// An unreadable run whose lease is free is pruned once its folder is past
// keeping, as nothing in it says when it started.
func TestAnUnreadableRunWhoseLeaseIsFreeIsPrunedByItsFoldersAge(t *testing.T) {
	tests := []struct {
		name string
		age  time.Duration
		kept bool
	}{
		{"20 days old", 20 * 24 * time.Hour, true},
		{"31 days old", 31 * 24 * time.Hour, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, newClock())
			run := unreadableStart(t, deadRun(t, s))
			if err := os.Chtimes(run.Dir(), epoch.Add(-tt.age), epoch.Add(-tt.age)); err != nil {
				t.Fatal(err)
			}

			startRun(t, s, apply(etl))

			if _, err := s.Run(run.Code()); (err == nil) != tt.kept {
				t.Errorf("Run(%s) after a start error = %v, want kept %v", run.Code(), err, tt.kept)
			}
		})
	}
}

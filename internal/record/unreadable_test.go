package record_test

import (
	"context"
	"errors"
	"fmt"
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

// closedLease starts a run of start on s, records events on it, then gives
// its lease up and makes it one this terrace can't probe.
func closedLease(t *testing.T, s *record.Store, start seam.RunStarted, events ...seam.Event) *record.Run {
	t.Helper()
	run, lease, err := s.Start(t.Context(), start, record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, events...)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	return unprobeable(t, run)
}

// A run read whole whose lease can't be probed is taken as alive: it holds
// its units as its state says, its Unsettled saying why.
func TestARunReadWholeWhoseLeaseCantBeProbedHoldsAsItsStateSays(t *testing.T) {
	s := openStore(t, newClock())
	run := closedLease(t, s, apply(api))

	_, _, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)

	overlap, ok := errors.AsType[*record.OverlapError](err)
	if !ok || overlap.Run.Code != run.Code() || overlap.Run.Unreadable != nil || !errors.Is(overlap.Run.Unsettled, os.ErrPermission) {
		t.Errorf("Start() error = %v, want an overlap naming %s, read whole, its lease that can't be probed its Unsettled", err, run.Code())
	}
}

// A run read whole that can't be closed here, its record one this user can
// read but not write to, stands as read: it holds its units as its state
// says, its Unsettled saying why.
func TestARunReadWholeThatCantBeSettledHoldsAsItsStateSays(t *testing.T) {
	asUser(t)
	s := openStore(t, newClock())
	run := deadRun(t, s)
	if err := os.Chmod(eventsFile(run), 0o400); err != nil {
		t.Fatal(err)
	}

	_, _, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)

	overlap, ok := errors.AsType[*record.OverlapError](err)
	if !ok || overlap.Run.Code != run.Code() || overlap.Run.Unreadable != nil || !deniedAs(overlap.Run.Unsettled, run) {
		t.Errorf("Start() error = %v, want an overlap naming %s, read whole, the close it couldn't write its Unsettled", err, run.Code())
	}
}

// A run read whole whose lease can't be probed holds nothing more than its
// state says: a plan holds nothing against an apply, and an apply waiting
// for its click, or an offer standing, isn't changing its units.
func TestARunReadWholeWhoseLeaseCantBeProbedHoldsNothingMore(t *testing.T) {
	asked := []seam.Event{summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}
	tests := []struct {
		name   string
		start  seam.RunStarted
		events []seam.Event
		verb   config.Verb
	}{
		{"an apply of a plan's units", plan(api), nil, config.VerbApply},
		{"a plan of the units of an apply waiting for its click", apply(api), asked, config.VerbPlan},
		{"a plan of the units of an offer standing", plan(api), asked, config.VerbPlan},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, newClock())
			closedLease(t, s, tt.start, tt.events...)

			_, lease, err := s.Start(t.Context(), started(tt.verb, api), record.Facts{}, nil)
			if err != nil {
				t.Fatalf("Start(%s %s) error = %v, want it to start", tt.verb, api, err)
			}
			_ = lease.Close()
		})
	}
}

// denied closes run's folder to this user, as a run started with sudo is,
// its folder last changed age before epoch.
func denied(t *testing.T, run *record.Run, age time.Duration) *record.Run {
	t.Helper()
	asUser(t)
	aged(t, run.Dir(), age)
	if err := os.Chmod(run.Dir(), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(run.Dir(), 0o700) })
	return run
}

// deniedAs reports whether err is a run's record closed to this user, in its
// folder.
func deniedAs(err error, run *record.Run) bool {
	unreadable, ok := errors.AsType[*record.UnreadableError](err)
	return ok && unreadable.Denied() && unreadable.Code == run.Code() && unreadable.Dir == run.Dir()
}

// A run closed to this user, as one started with sudo is, holds every unit
// while its folder has changed within the longest a plan lasts in the
// repo's config and a day, and says why, naming its folder.
func TestADeniedRunHoldsEveryUnitForItsPlanAndADay(t *testing.T) {
	s := openStore(t, newClock())
	run := denied(t, deadRun(t, s), 24*time.Hour)

	_, _, err := s.Start(t.Context(), apply(etl), record.Facts{}, nil)

	overlap, ok := errors.AsType[*record.OverlapError](err)
	if !ok || overlap.Run.Code != run.Code() || !deniedAs(overlap.Run.Unreadable, run) {
		t.Fatalf("Start() error = %v, want an overlap naming %s, closed to this user", err, run.Code())
	}
	if want := fmt.Sprintf("run %s may hold these units, as %v", run.Code(), overlap.Run.Unreadable); err.Error() != want {
		t.Errorf("the overlap says %q, want %q, never a blank state", err, want)
	}
}

// 4.4.4: a question past its plan's expiry is recorded expired by whoever
// looks, the run's lease unprobeable or not, so it's in no start's way.
func TestALapsedRunWhoseLeaseCantBeProbedExpires(t *testing.T) {
	clk := newClock()
	s := openStore(t, clk)
	run := closedLease(t, s, apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	clk.advance(2 * time.Hour)

	st, err := run.State(t.Context())

	if err != nil || st.State != seam.StateExpired {
		t.Errorf("State() of a lapsed run whose lease can't be probed = %s, %v, want it expired", st.State, err)
	}
	if _, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil); err != nil {
		t.Errorf("Start() over its units error = %v, want it to start", err)
	} else {
		_ = lease.Close()
	}
}

// A run closed to this user holds nothing once its folder hasn't changed
// for the longest a plan lasts, an hour here, and a day, and stays listed,
// unreadable; a sweep that can't prune it goes on past it.
func TestADeniedRunPastItsPlanAndADayHoldsNothing(t *testing.T) {
	for _, age := range []time.Duration{26 * time.Hour, 31 * 24 * time.Hour} {
		t.Run(age.String(), func(t *testing.T) {
			s := openStore(t, newClock())
			run := denied(t, deadRun(t, s), age)

			_, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
			if err != nil {
				t.Fatalf("Start() error = %v, want it to start", err)
			}
			_ = lease.Close()

			if st, ok := listed(t, s, run.Code()); !ok || !deniedAs(st.Unreadable, run) {
				t.Errorf("List() has %s %v, as %+v, want it listed, closed to this user", run.Code(), ok, st)
			}
		})
	}
}

// threeDayStore is a store of a repo whose config has a tier whose plans
// last three days.
func threeDayStore(t *testing.T) *record.Store {
	t.Helper()
	cfg, err := config.Parse([]byte(`tier "legacy" {
  match       = ["legacy/**"]
  plan_expiry = "72h"
}
`), "terrace.hcl")
	if err != nil {
		t.Fatal(err)
	}
	s, err := record.Open(record.Config{
		Dir: t.TempDir(), Identity: identity, Now: newClock().Now, Host: here, LongestPlanExpiry: cfg.LongestPlanExpiry(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A run closed to this user holds every unit for as long as the longest
// plan the repo's config allows can wait: two days on, a tier's three-day
// plan could still be waiting for its click.
func TestADeniedRunHoldsForTheLongestPlanTheConfigAllows(t *testing.T) {
	s := threeDayStore(t)
	run := denied(t, deadRun(t, s), 2*24*time.Hour)

	_, _, err := s.Start(t.Context(), apply(etl), record.Facts{}, nil)

	if overlap, ok := errors.AsType[*record.OverlapError](err); !ok || !deniedAs(overlap.Run.Unreadable, run) {
		t.Errorf("Start() error = %v, want an overlap naming %s, closed to this user", err, run.Code())
	}
}

// A run closed to this user holds nothing once the longest plan the repo's
// config allows, and a day, have passed since its folder last changed.
func TestADeniedRunPastTheLongestPlanAndADayHoldsNothing(t *testing.T) {
	s := threeDayStore(t)
	denied(t, deadRun(t, s), 4*24*time.Hour+time.Hour)

	_, lease, err := s.Start(t.Context(), apply(etl), record.Facts{}, nil)
	if err != nil {
		t.Fatalf("Start() error = %v, want it to start", err)
	}
	_ = lease.Close()
}

// An answer to a run closed to this user is refused as unreadable, its kind
// the state folder's failing, not a later terrace's.
func TestAnAnswerToADeniedRunIsRefusedWithItsKind(t *testing.T) {
	s := openStore(t, newClock())
	run := denied(t, deadRun(t, s), time.Hour)

	_, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)

	if kind, _ := errkind.Of(err); !deniedAs(err, run) || kind != errkind.KindState {
		t.Errorf("Cancel() of a run closed to this user error = %v, kind %q, want it unreadable, closed to this user, kind state", err, kind)
	}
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

			_, _, err := s.Start(t.Context(), started(tt.verb, tt.units...), record.Facts{}, nil)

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

			mine, lease, err := s.Start(t.Context(), started(tt.verb, tt.units...), record.Facts{}, nil)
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

// HoldsUnit takes an unreadable run as Overlap does: it holds the units its
// start names while its lease is held, and where even its start can't be
// read, every unit; once its lease is free, none.
func TestHoldsUnitTakesAnUnreadableRunAsOverlapDoes(t *testing.T) {
	tests := []struct {
		name  string
		lease func(*testing.T, *record.Store) *record.Run
		spoil func(*testing.T, *record.Run) *record.Run
		unit  unit.Path
		holds bool
	}{
		{"its own unit, its lease held", held, unreadable, api, true},
		{"another unit, its lease held", held, unreadable, etl, false},
		{"any unit, its start unreadable, its lease held", held, unreadableStart, etl, true},
		{"any unit, its events unopenable, its lease held", held, sealed, etl, true},
		{"any unit, its start unreadable, its lease free", deadRun, unreadableStart, etl, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, newClock())
			run := tt.spoil(t, tt.lease(t, s))
			runs, err := s.List(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(runs, func(r record.RunState) bool { return r.Code == run.Code() })
			if i < 0 {
				t.Fatalf("List() = %+v, want %s among them", runs, run.Code())
			}

			if got := runs[i].HoldsUnit(tt.unit); got != tt.holds {
				t.Errorf("HoldsUnit(%s) = %t, want %t", tt.unit, got, tt.holds)
			}
		})
	}
}

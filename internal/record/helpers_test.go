package record_test

import (
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

const identity = "github.com/acme/infra"

var epoch = time.Date(2026, 11, 17, 14, 0, 0, 0, time.UTC)

// clock is a clock the test moves on by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock { return &clock{now: epoch} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// openStore opens a store in a fresh state folder, on clk.
func openStore(t *testing.T, clk *clock) *record.Store {
	t.Helper()
	return openStoreIn(t, t.TempDir(), clk)
}

func openStoreIn(t *testing.T, dir string, clk *clock) *record.Store {
	t.Helper()
	s, err := record.Open(record.Config{Dir: dir, Identity: identity, Now: clk.Now})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	return s
}

// started is a run of verb over units, in a tier where apply and destroy
// need a person.
func started(verb seam.Verb, units ...string) seam.RunStarted {
	ev := seam.RunStarted{
		Verb:   verb,
		Target: "acme-prod/production",
		By:     seam.ByAgent,
		Tier:   "production",
		Levels: seam.TierLevels{Apply: seam.LevelHuman, Destroy: seam.LevelHuman},
		Count:  len(units),
	}
	for _, u := range units {
		ev.Units = append(ev.Units, seam.Unit{Path: u, Name: u})
	}
	return ev
}

func apply(units ...string) seam.RunStarted { return started(seam.VerbApply, units...) }

func plan(units ...string) seam.RunStarted { return started(seam.VerbPlan, units...) }

func destroy(units ...string) seam.RunStarted { return started(seam.VerbDestroy, units...) }

// allowed is ev in a tier that allows apply and destroy.
func allowed(ev seam.RunStarted) seam.RunStarted {
	ev.Levels = seam.TierLevels{Apply: seam.LevelAllow, Destroy: seam.LevelAllow}
	return ev
}

const (
	api      = "acme-prod/production/api"
	database = "acme-prod/production/api/database"
	etl      = "acme-prod/production/data/etl"
	stream   = "acme-prod/production/data/stream"
)

// summary is round's summary of one change to unit, which needs need and
// expires an hour after epoch.
func summary(round, rounds int, need seam.Need, unit string) seam.Summary {
	return seam.Summary{
		Round:     round,
		Rounds:    rounds,
		PlannedAt: epoch,
		ExpiresAt: epoch.Add(time.Hour),
		Needs:     need,
		Units: []seam.UnitChanges{{Unit: unit, Changes: []seam.Change{
			{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy"},
		}}},
	}
}

func asks(round int, need seam.Need) seam.ApprovalWaiting {
	return seam.ApprovalWaiting{Round: round, Needs: need, ExpiresAt: epoch.Add(time.Hour)}
}

var (
	approved = seam.Answered{Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal}
	rejected = seam.Answered{Answer: seam.AnswerRejected, By: seam.ByYou, Via: seam.ViaTerminal}
	expired  = seam.Answered{Answer: seam.AnswerExpired}
	cancel   = seam.CancelRequested{By: seam.ByYou, Via: seam.ViaTerminal}
)

func finished(end seam.State) seam.RunFinished {
	return seam.RunFinished{End: end, Round: 1, Rounds: 1}
}

// entries stamps events a minute apart from epoch.
func entries(events ...seam.Event) []seam.Entry {
	out := make([]seam.Entry, len(events))
	for i, ev := range events {
		out[i] = seam.Entry{Time: epoch.Add(time.Duration(i) * time.Minute), Event: ev}
	}
	return out
}

// fold is the state of a run with code k7f2 after events.
func fold(events ...seam.Event) record.RunState {
	if s, ok := events[0].(seam.RunStarted); ok && s.Code == "" {
		s.Code = "k7f2"
		events[0] = s
	}
	return record.Fold(entries(events...))
}

// startRun starts ev on s, failing the test where it's refused, and gives
// the lease up when the test ends.
func startRun(t *testing.T, s *record.Store, ev seam.RunStarted) *record.Run {
	t.Helper()
	run, lease, err := s.Start(ev, record.Facts{Root: "/home/acme/infra"})
	if err != nil {
		t.Fatalf("Start(%s %v) error = %v", ev.Verb, ev.Units, err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	return run
}

// appendAll appends events to run, failing the test where one isn't.
func appendAll(t *testing.T, run *record.Run, events ...seam.Event) {
	t.Helper()
	for _, ev := range events {
		if _, err := run.Append(ev); err != nil {
			t.Fatalf("Append(%s) error = %v", ev.Type(), err)
		}
	}
}

// waitingRun starts an apply of units on s that waits for need.
func waitingRun(t *testing.T, s *record.Store, need seam.Need, units ...string) *record.Run {
	t.Helper()
	run := startRun(t, s, apply(units...))
	appendAll(t, run, summary(1, 1, need, units[0]), asks(1, need))
	return run
}

func stateOf(t *testing.T, run *record.Run) record.RunState {
	t.Helper()
	st, err := run.State()
	if err != nil {
		t.Fatalf("State() of %s error = %v", run.Code(), err)
	}
	return st
}

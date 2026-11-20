package record_test

import (
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// longest is the longest a plan lasts in the tests' repo, whose config sets
// no expiry.
const longest = config.DefaultPlanExpiry

// identity is the repo the tests' runs are of.
var identity = repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()}

var epoch = time.Date(2026, 11, 17, 14, 0, 0, 0, time.UTC)

// here is the machine the tests' stores run on, as machine.This gives it.
var here = seam.Host{Name: "build-01", Machine: "3f1e2d4c-5b6a-4798-8a9b-0c1d2e3f4a5b", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"}

// clock is a clock the test moves on by hand, or by each reading of it.
type clock struct {
	mu   sync.Mutex
	now  time.Time
	tick time.Duration
}

func newClock() *clock { return &clock{now: epoch} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now
	c.now = c.now.Add(c.tick)
	return now
}

// ticking moves c on by d at each reading of it, as time passes while a
// store works.
func (c *clock) ticking(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick = d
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
	s, err := record.Open(record.Config{Dir: dir, Identity: identity, Now: clk.Now, Host: here, LongestPlanExpiry: longest})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	return s
}

// started is a run of verb over units, in a tier where apply and destroy
// need a person.
func started(verb config.Verb, units ...unit.Path) seam.RunStarted {
	ev := seam.RunStarted{
		Verb:   verb,
		Target: path("acme-prod/production"),
		By:     seam.ByAgent,
		Tier:   "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Count:  len(units),
	}
	for _, u := range units {
		ev.Units = append(ev.Units, seam.Unit{Path: u, Name: u.String()})
	}
	return ev
}

func apply(units ...unit.Path) seam.RunStarted { return started(config.VerbApply, units...) }

func plan(units ...unit.Path) seam.RunStarted { return started(config.VerbPlan, units...) }

func destroy(units ...unit.Path) seam.RunStarted { return started(config.VerbDestroy, units...) }

// allowed is ev in a tier that allows apply and destroy.
func allowed(ev seam.RunStarted) seam.RunStarted {
	ev.Levels = seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelAllow}
	return ev
}

var (
	api      = path("acme-prod/production/api")
	database = path("acme-prod/production/api/database")
	etl      = path("acme-prod/production/data/etl")
	stream   = path("acme-prod/production/data/stream")
)

// path is s as a unit path, which a test gives as a constant.
func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}

// summary is round's summary of one change to unit, which needs need and
// expires an hour after epoch.
func summary(round, rounds int, need seam.Need, u unit.Path) seam.Summary {
	return seam.Summary{
		Round:     round,
		Rounds:    rounds,
		PlannedAt: epoch,
		ExpiresAt: epoch.Add(time.Hour),
		Needs:     need,
		Units: []seam.UnitChanges{{Unit: u, Changes: []seam.Change{
			{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy"},
		}}},
	}
}

func asks(round int, need seam.Need) seam.ApprovalWaiting {
	return seam.ApprovalWaiting{Round: round, Needs: need, ExpiresAt: epoch.Add(time.Hour)}
}

// q1 and q2 are a run's first two questions, in rounds 1 and 2.
var (
	q1 = seam.Question{Round: 1, Seq: 1}
	q2 = seam.Question{Round: 2, Seq: 2}
)

// answered is q answered with a, by the person at a terminal; an expiry is
// by no one.
func answered(a seam.Answer, q seam.Question) seam.Answered {
	if a == seam.AnswerExpired {
		return seam.Answered{Question: q, Answer: a}
	}
	return seam.Answered{Question: q, Answer: a, By: seam.ByYou, Via: seam.ViaTerminal}
}

var (
	approved = answered(seam.AnswerApproved, q1)
	rejected = answered(seam.AnswerRejected, q1)
	expired  = answered(seam.AnswerExpired, q1)
	cancel   = seam.CancelRequested{By: seam.ByYou, Via: seam.ViaTerminal}
)

// waits is a unit waiting for the next round, planned against stream's mock
// outputs.
func waits(u unit.Path) seam.UnitWait {
	return seam.UnitWait{Unit: u, Reason: seam.WaitReasonMockOutputs, From: []unit.Path{stream}}
}

// progress is a round's progress, in its plan.
func progress(round int) seam.Progress {
	return seam.Progress{Phase: seam.PhasePlan, Round: round}
}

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

// fold is the state of a run with code k7f2 after events, each read back
// through the codec as a record holds it, failing the test where one isn't.
func fold(t *testing.T, events ...seam.Event) record.RunState {
	t.Helper()
	if s, ok := events[0].(seam.RunStarted); ok && s.Code == "" {
		s.Code = "k7f2"
		events[0] = s
	}
	stored := entries(events...)
	for i, e := range stored {
		b, _, err := seam.EncodeEntry(e)
		if err != nil {
			t.Fatalf("EncodeEntry(%s) error = %v", e.Event.Type(), err)
		}
		if stored[i], err = seam.UnmarshalEntry(b); err != nil {
			t.Fatalf("UnmarshalEntry(%s) error = %v", b, err)
		}
	}
	return record.Fold(stored)
}

// startRun starts ev on s, failing the test where it's refused, and gives
// the lease up when the test ends.
func startRun(t *testing.T, s *record.Store, ev seam.RunStarted) *record.Run {
	t.Helper()
	run, lease, err := s.Start(t.Context(), ev, record.Facts{Root: "/home/acme/infra"}, nil)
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
		if _, _, err := run.Append(t.Context(), ev); err != nil {
			t.Fatalf("Append(%s) error = %v", ev.Type(), err)
		}
	}
}

// waitingRun starts an apply of units on s whose first question, q1, waits
// for need.
func waitingRun(t *testing.T, s *record.Store, need seam.Need, units ...unit.Path) *record.Run {
	t.Helper()
	run := startRun(t, s, apply(units...))
	appendAll(t, run, summary(1, 1, need, units[0]), asks(1, need))
	return run
}

// offeredPlan starts a plan of units on s whose offer, q1, stands.
func offeredPlan(t *testing.T, s *record.Store, units ...unit.Path) *record.Run {
	t.Helper()
	run := startRun(t, s, plan(units...))
	appendAll(t, run, summary(1, 1, seam.NeedClick, units[0]), asks(1, seam.NeedClick))
	return run
}

// approve approves q on run from the person's terminal, failing the test
// where it doesn't land.
func approve(t *testing.T, run *record.Run, q seam.Question) record.RunState {
	t.Helper()
	st, err := run.Approve(t.Context(), q, seam.ByYou, seam.ViaTerminal)
	if err != nil {
		t.Fatalf("Approve(%+v) error = %v", q, err)
	}
	return st
}

func stateOf(t *testing.T, run *record.Run) record.RunState {
	t.Helper()
	st, err := run.State(t.Context())
	if err != nil {
		t.Fatalf("State() of %s error = %v", run.Code(), err)
	}
	return st
}

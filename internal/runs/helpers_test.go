package runs_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

var (
	epoch    = time.Date(2026, 11, 17, 14, 0, 0, 0, time.UTC)
	here     = seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"}
	identity = repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()}
	vpc      = path("acme-prod/production/platform/vpc")
	database = path("acme-prod/production/api/database")
	q1       = seam.Question{Round: 1, Seq: 1}
)

// clock is a clock the test moves on by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// openStore opens records in a fresh state folder, on clk.
func openStore(t *testing.T, clk *clock) *record.Store {
	t.Helper()
	s, err := record.Open(record.Config{
		Dir: t.TempDir(), Identity: identity, Now: clk.Now, Host: here, LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// started is a run of verb over vpc and database, in a tier where apply
// and destroy need a person.
func started(verb config.Verb) seam.RunStarted {
	return seam.RunStarted{
		Verb: verb, Target: path("acme-prod/production"), By: seam.ByAgent, Tier: "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Units:  []seam.Unit{{Path: vpc, Name: "platform/vpc"}, {Path: database, Name: "api/database"}},
		Count:  2,
	}
}

// startRun starts a run in s, its lease held until the test ends, as its
// process would hold it.
func startRun(t *testing.T, s *record.Store, ev seam.RunStarted, events ...seam.Event) *record.Run {
	t.Helper()
	run, lease, err := s.Start(t.Context(), ev, record.Facts{Root: "/home/acme/infra"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	appendAll(t, run, events...)
	return run
}

func appendAll(t *testing.T, run *record.Run, events ...seam.Event) {
	t.Helper()
	for _, ev := range events {
		if _, _, err := run.Append(t.Context(), ev); err != nil {
			t.Errorf("Append(%s) error = %v", ev.Type(), err)
		}
	}
}

// planned is round 1's summary: vpc changes, database doesn't.
func planned(need seam.Need) seam.Summary {
	return seam.Summary{
		Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: need,
		Units: []seam.UnitChanges{{Unit: vpc, Changes: []seam.Change{
			{Kind: seam.ChangeKindChange, Address: "terraform_data.main"},
		}}},
		Unchanged: []unit.Path{database},
	}
}

func asks(need seam.Need) seam.ApprovalWaiting {
	return seam.ApprovalWaiting{Round: 1, Needs: need, ExpiresAt: epoch.Add(time.Hour)}
}

func finished(end seam.State) seam.RunFinished {
	return seam.RunFinished{End: end, Round: 1, Rounds: 1, Next: []seam.Step{{Kind: seam.StepKindShow, Command: "terrace show k7f2"}}}
}

// waiting is a run of verb waiting at its first question for need.
func waiting(t *testing.T, s *record.Store, verb config.Verb, need seam.Need) *record.Run {
	t.Helper()
	return startRun(t, s, started(verb), planned(need), asks(need))
}

// applying is an apply, approved and applying.
func applying(t *testing.T, s *record.Store) *record.Run {
	t.Helper()
	run := waiting(t, s, config.VerbApply, seam.NeedClick)
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.ApplyStarted{Round: 1})
	return run
}

// result is what a call in the background returned.
type result struct {
	st  record.RunState
	err error
}

// background runs f, giving what it returns on the channel.
func background(f func() (record.RunState, error)) <-chan result {
	done := make(chan result, 1)
	go func() {
		st, err := f()
		done <- result{st, err}
	}()
	return done
}

// noGit is a git that finds every folder outside a work tree.
type noGit struct{}

func (noGit) TopLevel(_ context.Context, dir string) (string, error) {
	return "", fmt.Errorf("git rev-parse in %s: %w", dir, git.ErrNotRepository)
}

func (noGit) Tops(_ context.Context, dir string) (top, common string, err error) {
	return "", "", fmt.Errorf("git rev-parse in %s: %w", dir, git.ErrNotRepository)
}

func (noGit) CommonDir(_ context.Context, dir string) (string, error) {
	return "", fmt.Errorf("git rev-parse in %s: %w", dir, git.ErrNotRepository)
}

func (noGit) Remotes(context.Context, string) ([]git.Remote, error) { return nil, nil }

func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}

package start_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
)

// told keeps the reports a start tells, from whichever goroutine.
type told struct {
	mu      sync.Mutex
	reports []progress.Report
}

func (r *told) tell(rep progress.Report) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, rep)
}

// startedThenLanded is each of parts starting, then landing, in turn.
func startedThenLanded(parts ...progress.Part) []progress.Report {
	var out []progress.Report
	for _, p := range parts {
		out = append(out, progress.Report{Part: p}, progress.Report{Part: p, Landed: true})
	}
	return out
}

// Decision 85: a start tells each of its checks as it starts and as it
// lands, in the order it makes them; a survey its first two.
func TestStartTellsEachCheckAsItStartsAndLands(t *testing.T) {
	t.Run("a start", func(t *testing.T) {
		w := newWorld(t, estate)
		w.discover(prodAPI)
		var r told

		started, err := w.starter().Start(t.Context(), start.Input{Verb: config.VerbApply, Target: prodAPI.String(), Cwd: w.root, By: seam.ByAgent, Tell: r.tell})

		if err != nil {
			t.Fatalf("Start() error = %v", err)
		}
		t.Cleanup(func() { _ = started.Lease.Close() })
		if want := startedThenLanded(start.PartTerragrunt, start.PartUnits, start.PartLogins, start.PartConfig); !slices.Equal(r.reports, want) {
			t.Errorf("Start() told %+v, want %+v", r.reports, want)
		}
	})
	t.Run("a survey", func(t *testing.T) {
		w := newWorld(t, estate)
		var r told

		if _, err := w.starter().Survey(t.Context(), start.SurveyInput{Cwd: w.root, Whole: true, Tell: r.tell}); err != nil {
			t.Fatalf("Survey() error = %v", err)
		}

		if want := startedThenLanded(start.PartTerragrunt, start.PartUnits); !slices.Equal(r.reports, want) {
			t.Errorf("Survey() told %+v, want %+v", r.reports, want)
		}
	})
}

// A check that refuses the start lands all the same, and none after it
// starts.
func TestARefusedCheckLandsAndNoneAfterStarts(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	w.cloud.SignOut(profile("acme-prod"))
	var r told

	_, err := w.starter().Start(t.Context(), start.Input{Verb: config.VerbApply, Target: prodAPI.String(), Cwd: w.root, By: seam.ByAgent, Tell: r.tell})

	if _, ok := errors.AsType[*cloud.SignedOutError](err); !ok {
		t.Fatalf("Start() error = %v, want a *cloud.SignedOutError", err)
	}
	if want := startedThenLanded(start.PartTerragrunt, start.PartUnits, start.PartLogins); !slices.Equal(r.reports, want) {
		t.Errorf("Start() told %+v, want %+v", r.reports, want)
	}
}

// slowCloud answers as its cloud does after a second, counting the
// questions under way and the most there ever were.
type slowCloud struct {
	start.Cloud
	now, most atomic.Int32
}

func (c *slowCloud) Identity(ctx context.Context, creds cloud.Credentials) (cloud.Identity, error) {
	c.begin()
	defer c.now.Add(-1)
	time.Sleep(time.Second)
	return c.Cloud.Identity(ctx, creds)
}

// begin counts a question under way.
func (c *slowCloud) begin() {
	n := c.now.Add(1)
	for {
		most := c.most.Load()
		if n <= most || c.most.CompareAndSwap(most, n) {
			return
		}
	}
}

// 6.3.2, decision 85: a start asks of its phases' logins at once, so two
// take as long as one; where both are signed out, the first phase's
// refuses it.
func TestStartAsksOfItsLoginsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, estate)
		w.discover(prodAPI)
		w.cloud.SignOut(profile("acme-prod"))
		w.cloud.SignOut(profile("acme-prod-apply"))
		slow := &slowCloud{Cloud: w.cloud}
		s := w.starter()
		s.Cloud = slow
		began := time.Now()

		_, err := s.Start(t.Context(), start.Input{Verb: config.VerbApply, Target: prodAPI.String(), Cwd: w.root, By: seam.ByAgent})

		if out, ok := errors.AsType[*cloud.SignedOutError](err); !ok || out.Credentials != profile("acme-prod") {
			t.Errorf("Start() error = %v, want acme-prod's, the plan's, signed out", err)
		}
		if most := slow.most.Load(); most != 2 {
			t.Errorf("Start() asked %d logins at once at most, want both its phases', 2", most)
		}
		if took := time.Since(began); took != time.Second {
			t.Errorf("Start() took %v to ask two logins of a second each, want 1s", took)
		}
	})
}

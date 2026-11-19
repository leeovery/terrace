package start_test

import (
	"errors"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// 4.2.2–4.2.4, 4.S1, 4.S3, 4.S5: a run in the way of the agent's apply of
// acme-prod/production refuses it, named with what it's doing, and the
// refused run gets no record.
func TestStartRefusesARunInTheWayOfAnother(t *testing.T) {
	tests := []struct {
		name      string
		arrange   func(*testing.T, *record.Run)
		verb      config.Verb
		wantState seam.State
	}{
		{"4.S1 an apply beside an apply waiting for approval", waiting, config.VerbApply, seam.StateWaiting},
		{"4.S3 a plan beside an apply applying", applying, config.VerbPlan, seam.StateApplying},
		{"4.S5 an apply beside an apply still planning", func(*testing.T, *record.Run) {}, config.VerbApply, seam.StatePlanning},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, estate)
			w.discover(prodAPI, prodDatabase)
			first := w.started(t, config.VerbApply, "acme-prod/production")
			tt.arrange(t, first.Run)
			w.discover(prodAPI)

			_, err := w.start(t, tt.verb, prodAPI.String())

			e, ok := errors.AsType[*record.OverlapError](err)
			if !ok {
				t.Fatalf("Start(%s %s) error = %v, want a *record.OverlapError", tt.verb, prodAPI, err)
			}
			if e.Run.Code != first.Run.Code() || e.Run.State != tt.wantState {
				t.Errorf("Start(%s %s) refused for run %s %s, want %s %s", tt.verb, prodAPI, e.Run.Code, e.Run.State, first.Run.Code(), tt.wantState)
			}
			if runs := w.runs(t); len(runs) != 1 {
				t.Errorf("Start(%s %s), refused, left %d runs, want the first alone", tt.verb, prodAPI, len(runs))
			}
		})
	}
}

// 4.2.4, 4.S2, 4.S5: a plan beside an apply that isn't changing its units
// runs.
func TestStartRunsAPlanBesideAnApplyNotChangingItsUnits(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(*testing.T, *record.Run)
	}{
		{"4.S2 waiting for approval", waiting},
		{"4.S5 still planning", func(*testing.T, *record.Run) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, estate)
			w.discover(prodAPI, prodDatabase)
			first := w.started(t, config.VerbApply, "acme-prod/production")
			tt.arrange(t, first.Run)
			w.discover(prodAPI)

			if _, err := w.start(t, config.VerbPlan, prodAPI.String()); err != nil {
				t.Errorf("Start(plan %s) beside an apply %s error = %v, want it started", prodAPI, tt.name, err)
			}
		})
	}
}

// 2.1.4, 4.2.1, 10.1.2, 4.S4: a run in one worktree is in the way of an
// overlapping apply started from another worktree of the same repo.
func TestStartRefusesARunInTheWayFromAnotherWorktree(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, prodDatabase)
	first := w.started(t, config.VerbApply, "acme-prod/production")
	waiting(t, first.Run)
	second := w.checkout(t, "infra-agent", estate)

	_, err := w.startIn(t, second, config.VerbApply, "acme-prod")

	if e, ok := errors.AsType[*record.OverlapError](err); !ok || e.Run.Code != first.Run.Code() {
		t.Errorf("Start(apply acme-prod) in another worktree error = %v, want a *record.OverlapError naming %s", err, first.Run.Code())
	}
}

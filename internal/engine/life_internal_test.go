package engine

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// A close that finds its run ended by another process, as by a person's
// no while the engine failed, closes as the record ended it, beside the
// engine's error: an ended run is never left without its close.
func TestCloseTakesTheEndTheRecordGaveTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := rejectedRun(t)
		st, err := run.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		l := &life{run: run, st: st, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}
		lost := errors.New("the record went unreadable")

		err = l.close(t.Context(), seam.StateFailed, lost)

		if !errors.Is(err, lost) {
			t.Errorf("close() error = %v, want the engine's", err)
		}
		if st, _ := run.State(t.Context()); st.Finished == nil || st.Finished.End != seam.StateRejected {
			t.Errorf("the run's close = %+v, want rejected", st.Finished)
		}
	})
}

// rejectedRun is a run a person has rejected, its close unwritten.
func rejectedRun(t *testing.T) *record.Run {
	t.Helper()
	store, err := record.Open(record.Config{
		Dir:               t.TempDir(),
		Identity:          repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Host:              seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"},
		LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	database, err := unit.ParsePath("acme-prod/production/api/database")
	if err != nil {
		t.Fatal(err)
	}
	run, lease, err := store.Start(t.Context(), seam.RunStarted{
		Verb: config.VerbApply, Target: database, By: seam.ByAgent, Tier: "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Units:  []seam.Unit{{Path: database, Name: database.String()}}, Count: 1,
	}, record.Facts{Root: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	_, st, err := run.Append(t.Context(), seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run.Reject(t.Context(), st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	return run
}

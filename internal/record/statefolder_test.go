package record_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// closed sets path's mode to mode for the test, and back after it.
func closed(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	asUser(t)
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// 3.4.16: terrace's own state folder failing, as where the system won't let
// it make, open, read or write a file, is an error of kind state.
func TestTheStateFoldersFailuresCarryTheirKind(t *testing.T) {
	tests := []struct {
		name string
		fail func(t *testing.T, s *record.Store) error
	}{
		{"Open, the state folder unmakeable", func(t *testing.T, _ *record.Store) error {
			t.Helper()
			root := t.TempDir()
			closed(t, root, 0o500)
			_, err := record.Open(record.Config{Dir: filepath.Join(root, "state"), Identity: identity, Host: here, LongestPlanExpiry: longest})
			return err
		}},
		{"Start, the runs folder unwritable", func(t *testing.T, s *record.Store) error {
			t.Helper()
			closed(t, filepath.Join(s.Dir(), "runs"), 0o500)
			_, _, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
			return err
		}},
		{"List, the runs folder unreadable", func(t *testing.T, s *record.Store) error {
			t.Helper()
			startRun(t, s, apply(api))
			closed(t, filepath.Join(s.Dir(), "runs"), 0o300)
			_, err := s.List(t.Context())
			return err
		}},
		{"Append, the events file read-only", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := startRun(t, s, apply(api))
			closed(t, eventsFile(run), 0o400)
			_, _, err := run.Append(t.Context(), seam.NoteAttached{Text: "past it"})
			return err
		}},
		{"Append, a plan file that can't go after it", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := waitingRun(t, s, seam.NeedClick, api)
			stuckPlan(t, run, api)
			approve(t, run, q1)
			appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: api, Round: 1})
			_, _, err := run.Append(t.Context(), seam.RoundFinished{Round: 1, Applied: []unit.Path{api}})
			return err
		}},
		{"RoundDir, the run's folder unwritable", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := startRun(t, s, apply(api))
			closed(t, run.Dir(), 0o500)
			_, err := run.RoundDir(1)
			return err
		}},
		{"SavePlanJSON, the run's folder unwritable", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := startRun(t, s, apply(api))
			closed(t, run.Dir(), 0o500)
			return run.SavePlanJSON(1, api, []byte(`{}`))
		}},
		{"PlanJSON, its folder unreadable", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := startRun(t, s, apply(api))
			if err := run.SavePlanJSON(1, api, []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
			closed(t, filepath.Join(run.Dir(), "plan-json"), 0)
			_, err := run.PlanJSON(1, api)
			return err
		}},
		{"Facts, unreadable", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := startRun(t, s, apply(api))
			closed(t, filepath.Join(run.Dir(), "facts.json"), 0)
			_, err := run.Facts()
			return err
		}},
		{"LogFile, the run's folder unwritable", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := startRun(t, s, apply(api))
			closed(t, run.Dir(), 0o500)
			_, err := run.LogFile()
			return err
		}},
		{"NewScratch, the state folder unmakeable", func(t *testing.T, _ *record.Store) error {
			t.Helper()
			root := t.TempDir()
			closed(t, root, 0o500)
			_, err := record.NewScratch(filepath.Join(root, "state"))
			return err
		}},
		{"Scratch's LogFile, its folder unwritable", func(t *testing.T, _ *record.Store) error {
			t.Helper()
			s, err := record.NewScratch(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			closed(t, s.Dir(), 0o500)
			_, err = s.LogFile()
			return err
		}},
		{"Adopt, the run's folder closed", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := startRun(t, s, apply(api))
			f, err := os.Create(filepath.Join(t.TempDir(), "fd"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }() // only its fd is handed over
			closed(t, run.Dir(), 0)
			_, err = s.Adopt(run.Code(), f.Fd())
			return err
		}},
		{"ReadLog, unreadable", func(t *testing.T, s *record.Store) error {
			t.Helper()
			run := startRun(t, s, apply(api))
			f, err := run.LogFile()
			if err != nil {
				t.Fatal(err)
			}
			_ = f.Close()
			closed(t, filepath.Join(run.Dir(), "log"), 0)
			_, err = run.ReadLog()
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.fail(t, openStore(t, newClock()))

			if kind, _ := errkind.Of(err); kind != errkind.KindState {
				t.Errorf("error = %v, kind %q, want kind state", err, kind)
			}
		})
	}
}

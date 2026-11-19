package runnertest_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func TestStreamWritesTheSeededFilesThenTheOutput(t *testing.T) {
	report := filepath.Join(t.TempDir(), "run", "report.json")
	fake := runnertest.New()
	fake.SeedStream("/srv/infra", "terragrunt run", runnertest.Streamed{
		Files:  map[string][]byte{report: []byte("[]")},
		Stdout: []byte("out\n"),
		Stderr: []byte("err\n"),
		Ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}},
	})
	var both bytes.Buffer
	cmd := runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"run"}}

	ending, err := fake.Stream(t.Context(), cmd, runner.Output{Stdout: &both, Stderr: &both})

	if err != nil || !ending.Signalled() {
		t.Fatalf("Stream(%s) = %v, %v, want the seeded ending", cmd, ending, err)
	}
	if got := both.String(); got != "out\nerr\n" {
		t.Errorf("Stream(%s) wrote %q, want the seeded stdout then stderr", cmd, got)
	}
	if got, err := os.ReadFile(report); err != nil || string(got) != "[]" {
		t.Errorf("Stream(%s) wrote %s as %q, %v, want the seeded file", cmd, report, got, err)
	}
}

func TestStreamHandsOverTheSeededIDsFirst(t *testing.T) {
	fake := runnertest.New()
	started := runner.Started{Pid: 4242, Group: 4242}
	fake.SeedStream("/srv/infra", "terragrunt run", runnertest.Streamed{Started: started, Stdout: []byte("out\n")})
	var out bytes.Buffer
	var got []runner.Started
	var wroteFirst bool
	onStart := func(s runner.Started) { got, wroteFirst = append(got, s), out.Len() > 0 }

	_, err := fake.Stream(t.Context(), runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"run"}}, runner.Output{Stdout: &out, OnStart: onStart})

	if err != nil || len(got) != 1 || got[0] != started || wroteFirst {
		t.Errorf("Stream() handed over %+v, %v, output first %v, want %+v alone, before any output", got, err, wroteFirst, started)
	}
}

// openLog is a file of the test's own holding held, open to append as a
// run's log is.
func openLog(t *testing.T, held string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(path, []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// Streamed through a file, the seeded output goes after what the file
// held, and to the run's writer as the real runner reads it from there.
func TestStreamFileAppendsTheSeededOutputToTheFileAndHandsItOver(t *testing.T) {
	log := openLog(t, "earlier\n")
	fake := runnertest.New()
	fake.SeedStream("/srv/infra", "terragrunt run", runnertest.Streamed{Stdout: []byte("out\n"), Stderr: []byte("err\n")})
	var out bytes.Buffer
	cmd := runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"run"}}

	_, err := fake.StreamFile(t.Context(), cmd, runner.FileOutput{File: log, Out: &out})

	if got, readErr := os.ReadFile(log.Name()); err != nil || readErr != nil || string(got) != "earlier\nout\nerr\n" {
		t.Errorf("StreamFile(%s) left the file %q, %v, %v, want the seeded stdout then stderr after what it held", cmd, got, err, readErr)
	}
	if got := out.String(); got != "out\nerr\n" {
		t.Errorf("StreamFile(%s) handed over %q, want the seeded stdout then stderr", cmd, got)
	}
}

// A run given no file to write to never starts, as the real runner's
// doesn't.
func TestStreamFileRefusesARunGivenNoFile(t *testing.T) {
	fake := runnertest.New()
	fake.SeedStream("/srv/infra", "terragrunt run", runnertest.Streamed{})
	cmd := runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"run"}}

	_, err := fake.StreamFile(t.Context(), cmd, runner.FileOutput{})

	if !errors.Is(err, runner.ErrNotStarted) || len(fake.Ran()) != 0 {
		t.Errorf("StreamFile(%s) given no file = %v after running %d, want ErrNotStarted, nothing run", cmd, err, len(fake.Ran()))
	}
}

func TestStreamRefusesAnUnseededCommand(t *testing.T) {
	cmd := runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"find"}}

	_, err := runnertest.New().Stream(t.Context(), cmd, runner.Output{})

	if err == nil {
		t.Errorf("Stream(%s) of nothing seeded = nil error, want one naming it", cmd)
	}
}

// A run of an ended context never starts, as the real runner's doesn't:
// its error is the context's, of a run not started, and nothing ran.
func TestARunOfAnEndedContextReturnsItsError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cmd := runner.Command{Name: "terragrunt", Args: []string{"run"}}
	log := openLog(t, "")
	tests := []struct {
		name string
		run  func(*runnertest.Fake) error
	}{
		{"whole", func(f *runnertest.Fake) error { _, err := f.Run(ctx, cmd); return err }},
		{"streamed", func(f *runnertest.Fake) error { _, err := f.Stream(ctx, cmd, runner.Output{}); return err }},
		{"streamed through a file", func(f *runnertest.Fake) error {
			_, err := f.StreamFile(ctx, cmd, runner.FileOutput{File: log})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.Seed("", "terragrunt run", runner.Result{}, nil)
			fake.SeedStream("", "terragrunt run", runnertest.Streamed{})

			err := tt.run(fake)

			if !errors.Is(err, context.Canceled) || !errors.Is(err, runner.ErrNotStarted) || len(fake.Ran()) != 0 {
				t.Errorf("a run of an ended context = %v after running %d, want context.Canceled and ErrNotStarted, nothing run", err, len(fake.Ran()))
			}
		})
	}
}

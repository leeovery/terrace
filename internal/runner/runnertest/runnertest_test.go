package runnertest_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

// A run seeded as signalled calls its OnInterrupt once, before its output,
// as the real one calls it before it signals; one seeded as ending by
// itself doesn't.
func TestStreamCallsOnInterruptForARunSeededSignalled(t *testing.T) {
	tests := []struct {
		name   string
		ending runner.Ending
		want   int
	}{
		{"interrupted", runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}, 1},
		{"interrupted, then killed", runner.Ending{Signals: []syscall.Signal{syscall.SIGINT, syscall.SIGKILL}}, 1},
		{"ending by itself", runner.Ending{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.SeedStream("/srv/infra", "terragrunt run", runnertest.Streamed{Stdout: []byte("out\n"), Ending: tt.ending})
			var out bytes.Buffer
			var calls int
			var wroteFirst bool
			onInterrupt := func() { calls, wroteFirst = calls+1, out.Len() > 0 }

			_, err := fake.Stream(t.Context(), runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"run"}},
				runner.Output{Stdout: &out, OnInterrupt: onInterrupt})

			if err != nil || calls != tt.want || wroteFirst {
				t.Errorf("Stream() called OnInterrupt %d times, output first %v, %v; want %d, before any output", calls, wroteFirst, err, tt.want)
			}
		})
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

// A run given a file the real runner can't stream through never starts,
// as the real runner's doesn't.
func TestStreamFileRefusesAFileTheRealRunnerRefuses(t *testing.T) {
	tests := []struct {
		name string
		// setup is the file the run is given.
		setup func(t *testing.T) *os.File
	}{
		{name: "none", setup: func(*testing.T) *os.File { return nil }},
		{name: "one open to write from its start", setup: func(t *testing.T) *os.File {
			f, err := os.OpenFile(filepath.Join(t.TempDir(), "log"), os.O_WRONLY|os.O_CREATE, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = f.Close() })
			return f
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.SeedStream("/srv/infra", "terragrunt run", runnertest.Streamed{})
			cmd := runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"run"}}

			_, err := fake.StreamFile(t.Context(), cmd, runner.FileOutput{File: tt.setup(t)})

			if !errors.Is(err, runner.ErrUnfollowable) || !errors.Is(err, runner.ErrNotStarted) || len(fake.Ran()) != 0 {
				t.Errorf("StreamFile(%s) given %s = %v after running %d, want ErrUnfollowable and ErrNotStarted, nothing run", cmd, tt.name, err, len(fake.Ran()))
			}
		})
	}
}

// refusing refuses every write.
type refusing struct{ err error }

func (r refusing) Write([]byte) (int, error) { return 0, r.err }

// A writer that fails is handed no more, as the real runner's isn't: its
// error is an ErrFollowFailed beside the seeded one, and the seeded ending
// stands, the file still written whole.
func TestStreamFileKeepsTheSeededEndingPastAWriterThatFails(t *testing.T) {
	log := openLog(t, "")
	fake := runnertest.New()
	seeded := runner.Ending{Left: []syscall.Signal{syscall.SIGTERM}}
	fake.SeedStream("/srv/infra", "terragrunt run", runnertest.Streamed{Stdout: []byte("out\n"), Stderr: []byte("err\n"), Ending: seeded, Err: runnertest.Exit(1)})
	cmd := runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"run"}}
	full := errors.New("full")

	ending, err := fake.StreamFile(t.Context(), cmd, runner.FileOutput{File: log, Out: refusing{full}})

	exit, exited := errors.AsType[*runner.ExitError](err)
	if !errors.Is(err, full) || !errors.Is(err, runner.ErrFollowFailed) || !exited || exit.Code != 1 {
		t.Errorf("StreamFile(%s) through a writer that fails = %v, want its error, an ErrFollowFailed, beside the seeded exit status 1", cmd, err)
	}
	if !slices.Equal(ending.Left, seeded.Left) {
		t.Errorf("StreamFile(%s) through a writer that fails ended %v, want the seeded %v", cmd, ending, seeded)
	}
	if got, readErr := os.ReadFile(log.Name()); readErr != nil || string(got) != "out\nerr\n" {
		t.Errorf("StreamFile(%s) through a writer that fails left the file %q, %v, want the seeded stdout then stderr", cmd, got, readErr)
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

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

func TestStreamRefusesAnUnseededCommand(t *testing.T) {
	cmd := runner.Command{Dir: "/srv/infra", Name: "terragrunt", Args: []string{"find"}}

	_, err := runnertest.New().Stream(t.Context(), cmd, runner.Output{})

	if err == nil {
		t.Errorf("Stream(%s) of nothing seeded = nil error, want one naming it", cmd)
	}
}

func TestStreamReturnsAnEndedContextsError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	fake := runnertest.New()
	fake.SeedStream("", "terragrunt run", runnertest.Streamed{})

	_, err := fake.Stream(ctx, runner.Command{Name: "terragrunt", Args: []string{"run"}}, runner.Output{})

	if !errors.Is(err, context.Canceled) || len(fake.Ran()) != 0 {
		t.Errorf("Stream with an ended context = %v after running %d, want context.Canceled and nothing run", err, len(fake.Ran()))
	}
}

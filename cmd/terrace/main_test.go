package main

import (
	"bytes"
	"os"
	"slices"
	"syscall"
	"testing"

	"github.com/leeovery/terrace/internal/launch"
)

func noEnv(string) string { return "" }

func runOn(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	p := process{args: args, stdout: &out, stderr: &errOut}
	p.app.Getenv = noEnv
	code = run(t.Context(), p)
	return code, out.String(), errOut.String()
}

func TestRunPrintsTheVersion(t *testing.T) {
	code, stdout, _ := runOn(t, "--version")

	if want := "terrace " + version + "\n"; code != 0 || stdout != want {
		t.Errorf("run(--version) = %d, %q; want 0, %q", code, stdout, want)
	}
}

func TestRunRefusesAnUnknownCommand(t *testing.T) {
	code, stdout, stderr := runOn(t, "frobnicate")

	if want := "terrace: unknown command \"frobnicate\" for \"terrace\"\n"; code != 2 || stdout != "" || stderr != want {
		t.Errorf("run(frobnicate) = %d, stdout %q, stderr %q; want 2 and %q", code, stdout, stderr, want)
	}
}

// 4.6.8, 4.8.7: a run's own process takes a terminate as the stop an
// interrupt is; every other command leaves a terminate to the system.
func TestStopSignals(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []os.Signal
	}{
		{"the run's process", []string{launch.ProcessCommand, "k7f2"}, []os.Signal{os.Interrupt, syscall.SIGTERM}},
		{"a start", []string{"apply", "acme-prod/production"}, []os.Signal{os.Interrupt}},
		{"a cancel", []string{"cancel", "k7f2"}, []os.Signal{os.Interrupt}},
		{"no command", nil, []os.Signal{os.Interrupt}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stopSignals(tt.args); !slices.Equal(got, tt.want) {
				t.Errorf("stopSignals(%q) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

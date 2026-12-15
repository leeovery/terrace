package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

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
	var out bytes.Buffer
	p := process{args: []string{"--version"}, version: "0.1.0", stdout: &out, stderr: io.Discard}
	p.app.Getenv = noEnv

	code := run(t.Context(), p)

	if want := "terrace 0.1.0\n"; code != 0 || out.String() != want {
		t.Errorf("run(--version) = %d, %q; want 0, %q", code, out.String(), want)
	}
}

func TestRunRefusesAnUnknownCommand(t *testing.T) {
	code, stdout, stderr := runOn(t, "frobnicate")

	if want := "terrace: there's no command \"frobnicate\"\n\nnext\n  see the commands\n    terrace --help\n"; code != 2 || stdout != "" || stderr != want {
		t.Errorf("run(frobnicate) = %d, stdout %q, stderr %q; want 2 and %q", code, stdout, stderr, want)
	}
}

// The hook terrace 0.3.0 wired reads the tool call Claude Code sends on
// the process's stdin, and lets it through, saying nothing.
func TestRunGivesTheHookItsStdin(t *testing.T) {
	var out, errOut bytes.Buffer
	p := process{
		args:   []string{"hook"},
		stdin:  strings.NewReader(`{"tool_name": "Bash", "tool_input": {"command": "tofu apply"}}`),
		stdout: &out, stderr: &errOut,
	}
	p.app.Getenv = noEnv

	code := run(t.Context(), p)

	if code != 0 || out.String() != "" || errOut.String() != "" {
		t.Errorf("run(hook) = %d, %q, %q; want 0 and nothing written", code, out.String(), errOut.String())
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

// A SIGHUP the process started with ignored, as under nohup, stays ignored
// and ends nothing; SIGTERM still ends the context.
func TestTerminatedLeavesAnIgnoredSIGHUPIgnored(t *testing.T) {
	signal.Ignore(syscall.SIGHUP)
	t.Cleanup(func() {
		// Reset alone leaves Go taking SIGHUP as ignored; a Notify takes
		// that back, and Stop then gives the signal its default.
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGHUP)
		signal.Stop(c)
	})
	ctx, stop := terminated(t.Context())
	defer stop()

	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}

	select {
	case <-ctx.Done():
		t.Fatal("an ignored SIGHUP ended the context")
	case <-time.After(200 * time.Millisecond):
	}
	if !signal.Ignored(syscall.SIGHUP) {
		t.Error("SIGHUP is no longer ignored")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("SIGTERM left the context going")
	}
}

// SIGTERM and SIGHUP end the context the lists run under, as an interrupt
// ends every command's, so a list stops Terragrunt and cleans up; and
// SIGQUIT the context a hushed list runs under, rather than the process.
func TestTheListsSignalsEndTheirContexts(t *testing.T) {
	tests := []struct {
		sig   syscall.Signal
		ended func(context.Context) (context.Context, context.CancelFunc)
	}{
		{syscall.SIGTERM, terminated},
		{syscall.SIGHUP, terminated},
		{syscall.SIGQUIT, quit},
	}
	for _, tt := range tests {
		sig := tt.sig
		t.Run(sig.String(), func(t *testing.T) {
			ctx, stop := tt.ended(t.Context())
			defer stop()

			if err := syscall.Kill(os.Getpid(), sig); err != nil {
				t.Fatal(err)
			}

			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				t.Errorf("%s left the context going", sig)
			}
		})
	}
}

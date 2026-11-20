package main

import (
	"bytes"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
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
// ends every command's, so a list stops Terragrunt and cleans up.
func TestTerminatedEndsOnSIGTERMAndSIGHUP(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, stop := terminated(t.Context())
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

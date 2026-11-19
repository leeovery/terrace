package main

import (
	"bytes"
	"testing"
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

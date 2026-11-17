package main

import (
	"bytes"
	"testing"
)

func noEnv(string) string { return "" }

func TestRunPrintsTheVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := run(t.Context(), []string{"--version"}, noEnv, &stdout, &stderr)

	if want := "terrace " + version + "\n"; code != 0 || stdout.String() != want {
		t.Errorf("run(--version) = %d, %q; want 0, %q", code, stdout.String(), want)
	}
}

func TestRunRefusesAnUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := run(t.Context(), []string{"frobnicate"}, noEnv, &stdout, &stderr)

	if want := "terrace: unknown command \"frobnicate\" for \"terrace\"\n"; code != 2 || stdout.String() != "" || stderr.String() != want {
		t.Errorf("run(frobnicate) = %d, stdout %q, stderr %q; want 2 and %q", code, stdout.String(), stderr.String(), want)
	}
}

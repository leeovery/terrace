package main

import (
	"bytes"
	"strings"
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

	if code != 2 || !strings.Contains(stderr.String(), "frobnicate") {
		t.Errorf("run(frobnicate) = %d, stderr %q; want 2 and an error naming the command", code, stderr.String())
	}
}

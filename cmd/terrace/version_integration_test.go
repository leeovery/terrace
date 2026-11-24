//go:build integration

package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// 12.1.7: a binary built as .press.toml builds a release prints the version
// the build set.
func TestABinaryBuiltAsAReleasePrintsItsVersion(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "terrace")
	build := exec.CommandContext(t.Context(), "go", "build", "-trimpath",
		"-ldflags", "-s -w -X main.version=0.1.0", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	out, err := exec.CommandContext(t.Context(), bin, "--version").Output()

	if want := "terrace 0.1.0\n"; err != nil || string(out) != want {
		t.Errorf("terrace --version = %q, %v; want %q", out, err, want)
	}
}

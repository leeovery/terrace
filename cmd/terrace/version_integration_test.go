//go:build integration

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/shellword"
)

// pressBuild is .press.toml's build command for the binary.
var pressBuild = regexp.MustCompile(`(?m)^build = '(.+)'$`)

// 12.1.7: a binary built as .press.toml builds a release, by sh from the
// module's root with press's Go environment, prints the version the build
// set.
func TestABinaryBuiltAsAReleasePrintsItsVersion(t *testing.T) {
	root := filepath.Join("..", "..")
	config, err := os.ReadFile(filepath.Join(root, ".press.toml"))
	if err != nil {
		t.Fatal(err)
	}
	found := pressBuild.FindSubmatch(config)
	if found == nil {
		t.Fatalf(".press.toml has no build line matching %s", pressBuild)
	}
	bin := filepath.Join(t.TempDir(), "terrace")
	command := strings.NewReplacer("{version}", "0.1.0", "{out}", shellword.Quote(bin)).Replace(string(found[1]))
	build := exec.CommandContext(t.Context(), "sh", "-c", command)
	build.Dir = root
	// -buildvcs=false keeps git out of the build: the version checked is the
	// one the build sets, not one stamped from the checkout.
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-buildvcs=false", "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", command, err, out)
	}

	out, err := exec.CommandContext(t.Context(), bin, "--version").Output()

	if want := "terrace 0.1.0\n"; err != nil || string(out) != want {
		t.Errorf("terrace --version = %q, %v; want %q", out, err, want)
	}
}

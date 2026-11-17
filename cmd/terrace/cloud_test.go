package main

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

const cloudbuild = "github.com/leeovery/terrace/internal/cloud/cloudbuild"

// buildsCloud reports whether the binary builds its cloud yet. The change
// that wires cloudbuild into the commands sets it, and the test below then
// holds the binary to cloudbuild, the one place a build picks its cloud.
const buildsCloud = false

func TestTheBinaryBuildsItsCloudThroughCloudbuild(t *testing.T) {
	for _, tags := range []string{"", "demo"} {
		t.Run("tags "+tags, func(t *testing.T) {
			reaches := slices.Contains(linked(t, tags), cloudbuild)
			if !buildsCloud {
				if reaches {
					t.Fatal("cmd/terrace links cloudbuild now: set buildsCloud")
				}
				t.Skip("cmd/terrace builds no cloud until the commands that ask the cloud wire cloudbuild in")
			}
			if !reaches {
				t.Errorf("cmd/terrace built with tags %q doesn't link %s", tags, cloudbuild)
			}
		})
	}
}

// linked is every package cmd/terrace links when built with tags, listed
// offline.
func linked(t *testing.T, tags string) []string {
	t.Helper()
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "-mod=readonly")
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-tags", tags, ".").Output()
	if err != nil {
		t.Fatalf("go list -deps -tags %q: %v", tags, err)
	}
	return strings.Fields(string(out))
}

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

// The binary builds its cloud through cloudbuild, the one place a build
// picks its cloud, under every build's tags.
func TestTheBinaryBuildsItsCloudThroughCloudbuild(t *testing.T) {
	for _, tags := range []string{"", "demo"} {
		t.Run("tags "+tags, func(t *testing.T) {
			if !slices.Contains(linked(t, tags), cloudbuild) {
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

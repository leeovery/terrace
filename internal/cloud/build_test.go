package cloud_test

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/leeovery/terrace"

// goList is go list's answer for args, offline.
func goList(t *testing.T, args ...string) []string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", append([]string{"list"}, args...)...)
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=-mod=readonly")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %v: %v", args, err)
	}
	return strings.Fields(string(out))
}

func TestNoBuildOfTheBinaryCarriesTheFake(t *testing.T) {
	for _, tags := range []string{"", "demo"} {
		t.Run("tags "+tags, func(t *testing.T) {
			deps := goList(t, "-deps", "-tags", tags, module+"/cmd/...")

			if slices.Contains(deps, module+"/internal/cloud/cloudfake") {
				t.Errorf("the binary built with tags %q imports cloudfake", tags)
			}
		})
	}
}

func TestEachBuildCarriesOneCloud(t *testing.T) {
	tests := []struct {
		tags        string
		want, never string
	}{
		{"", "aws.go", "demo.go"},
		{"demo", "demo.go", "aws.go"},
	}
	for _, tt := range tests {
		t.Run("tags "+tt.tags, func(t *testing.T) {
			files := goList(t, "-tags", tt.tags, "-f", "{{join .GoFiles \" \"}}", module+"/internal/cloud")

			if !slices.Contains(files, tt.want) || slices.Contains(files, tt.never) {
				t.Errorf("internal/cloud built with tags %q has %v, want %s and never %s", tt.tags, files, tt.want, tt.never)
			}
		})
	}
}

// TestTheDemoBuildMakesNoClientOfAWS holds the stand-in off the network: the
// SDK's config reader links AWS's clients in, but the package itself
// imports none, and nothing that makes a request.
func TestTheDemoBuildMakesNoClientOfAWS(t *testing.T) {
	imports := goList(t, "-tags", "demo", "-f", "{{join .Imports \" \"}}", module+"/internal/cloud")

	for _, i := range imports {
		if strings.HasPrefix(i, "github.com/aws/aws-sdk-go-v2/service/") || strings.HasPrefix(i, "github.com/aws/aws-sdk-go-v2/credentials") || strings.HasPrefix(i, "net") {
			t.Errorf("internal/cloud built with tags demo imports %s", i)
		}
	}
}

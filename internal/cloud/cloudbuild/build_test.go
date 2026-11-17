package cloudbuild_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudbuild"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

const module = "github.com/leeovery/terrace"

// deps are the packages a build with tags of pkg imports, offline.
func deps(t *testing.T, tags, pkg string) []string {
	t.Helper()
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "-mod=readonly")
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-tags", tags, pkg).Output()
	if err != nil {
		t.Fatalf("go list -deps -tags %q %s: %v", tags, pkg, err)
	}
	return strings.Fields(string(out))
}

func TestNewBuildsThisBuildsCloud(t *testing.T) {
	if _, err := cloudbuild.New(cloud.Config{Home: t.TempDir(), Now: time.Now}); err != nil {
		t.Errorf("New() error = %v", err)
	}
}

func TestNoBuildOfTheBinaryCarriesTheFake(t *testing.T) {
	for _, tags := range []string{"", "demo"} {
		t.Run("tags "+tags, func(t *testing.T) {
			if slices.Contains(deps(t, tags, module+"/cmd/..."), module+"/internal/cloud/cloudtest") {
				t.Errorf("the binary built with tags %q imports cloudtest", tags)
			}
		})
	}
}

func TestTheReleaseBuildCarriesNoStandIn(t *testing.T) {
	got := deps(t, "", module+"/internal/cloud/cloudbuild")

	if !slices.Contains(got, module+"/internal/cloud/awscloud") || slices.Contains(got, module+"/internal/cloud/democloud") {
		t.Errorf("the release build's cloud imports %v, want awscloud and never democloud", got)
	}
}

// TestTheDemoBuildCarriesNoAWSNorNetwork holds the stand-in off the
// network: the demo build's cloud links none of the SDK and no network
// package, so no config loader, credential chain, instance metadata or
// request can run in it.
func TestTheDemoBuildCarriesNoAWSNorNetwork(t *testing.T) {
	got := deps(t, "demo", module+"/internal/cloud/cloudbuild")

	if !slices.Contains(got, module+"/internal/cloud/democloud") {
		t.Errorf("the demo build's cloud imports %v, want democloud", got)
	}
	for _, d := range got {
		if strings.HasPrefix(d, "github.com/aws/") || d == module+"/internal/cloud/awscloud" || d == "net" || d == "net/http" {
			t.Errorf("the demo build's cloud imports %s", d)
		}
	}
}

package terragrunt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// The paths testdata's samples name the world and a run's folders by, in
// place of the paths of the test that captured them: the world's is the
// default world's, as recordings name it.
const (
	sampleWorld   = "/private/tmp/terrace-demo"
	sampleRoot    = sampleWorld + "/home/infra"
	sampleRun     = "/private/tmp/terrace-run"
	samplePlanRun = "/private/tmp/terrace-plan-run"
)

// readSample is testdata's sample name, with its run's folder, sampleRun,
// named by runDir where one is given.
func readSample(t *testing.T, name string, runDir ...string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	if len(runDir) > 0 {
		b = []byte(strings.ReplaceAll(string(b), sampleRun, runDir[0]))
	}
	return b
}

// logFile is a run's log in a folder of the test's own, open to append as
// a run's record opens it.
func logFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(t.TempDir(), "log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// logged is what log, a file of the test's own, holds.
func logged(t *testing.T, log *os.File) []byte {
	t.Helper()
	b, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustPath(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// wantKind fails the test where err's kind isn't want.
func wantKind(t *testing.T, err error, want errkind.Kind) {
	t.Helper()
	if got, _ := errkind.Of(err); got != want {
		t.Errorf("error %v is of kind %q, want %q", err, got, want)
	}
}

func mustPaths(t *testing.T, ss ...string) []unit.Path {
	t.Helper()
	out := make([]unit.Path, len(ss))
	for i, s := range ss {
		out[i] = mustPath(t, s)
	}
	return out
}

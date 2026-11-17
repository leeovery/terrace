package childenv_test

import (
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/childenv"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func TestOnlyKeepsTheNamedEntries(t *testing.T) {
	environ := []string{"PATH=/usr/bin", "GIT_DIR=/elsewhere", "HOME=/home/acme", "GIT_DIR_X=1"}

	got := childenv.Only(environ, "PATH", "HOME", "GIT_DIR_")

	if want := []string{"PATH=/usr/bin", "HOME=/home/acme"}; !slices.Equal(got, want) {
		t.Errorf("Only(%q) = %q, want %q", environ, got, want)
	}
	if environ[1] != "GIT_DIR=/elsewhere" {
		t.Errorf("Only changed its input to %q", environ)
	}
}

func TestWithoutDropsTheNamedEntries(t *testing.T) {
	environ := []string{"AWS_PROFILE=acme-prod", "PATH=/usr/bin", "AWS_PROFILE_X=1"}

	got := childenv.Without(environ, "AWS_PROFILE")

	if want := []string{"PATH=/usr/bin", "AWS_PROFILE_X=1"}; !slices.Equal(got, want) {
		t.Errorf("Without(%q) = %q, want %q", environ, got, want)
	}
}

func TestWithSetsEachPairOnce(t *testing.T) {
	environ := []string{"LC_ALL=fr_FR.UTF-8", "PATH=/usr/bin", "LC_ALL=de_DE.UTF-8"}

	got := childenv.With(environ, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")

	if want := []string{"PATH=/usr/bin", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0"}; !slices.Equal(got, want) {
		t.Errorf("With(%q) = %q, want %q", environ, got, want)
	}
}

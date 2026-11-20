package misetest_test

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/misetest"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// A terragrunt in mise's shims folder gives mise's own folder; none on the
// PATH, or one of another install, fails, saying how to get the pinned
// tools, never passing as if the suite had run.
func TestData(t *testing.T) {
	tests := []struct {
		name    string
		shim    string
		lookErr error
		want    string
	}{
		{"a mise shim", "/Users/acme/.local/share/mise/shims/terragrunt", nil, "/Users/acme/.local/share/mise"},
		{"none on the PATH", "", exec.ErrNotFound, ""},
		{"another install", "/opt/homebrew/bin/terragrunt", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := misetest.Data(tt.shim, tt.lookErr)

			if tt.want != "" {
				if got != tt.want || err != nil {
					t.Errorf("Data(%q, %v) = %q, %v; want %q", tt.shim, tt.lookErr, got, err, tt.want)
				}
				return
			}
			if !errors.Is(err, misetest.ErrNoShim) || !strings.Contains(err.Error(), "mise install") {
				t.Errorf("Data(%q, %v) error = %v, want ErrNoShim saying to run mise install", tt.shim, tt.lookErr, err)
			}
		})
	}
}

package main

import (
	"runtime/debug"
	"testing"
)

// stampedWith is build info whose main module's version is version.
func stampedWith(version string) func() (*debug.BuildInfo, bool) {
	return func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: version}}, true
	}
}

// 12.1.7: a release prints the version its build set; go install prints
// the module's.
func TestVersionOf(t *testing.T) {
	tests := []struct {
		name, set, stamped, want string
	}{
		{"prints the version the build set", "0.1.0", "v0.0.9", "0.1.0"},
		{"prints a tagged module's version without its v", "", "v0.1.0", "0.1.0"},
		{"prints a checkout's pseudo-version without its v", "",
			"v0.0.0-20261124103000-0e92c8510bef+dirty", "0.0.0-20261124103000-0e92c8510bef+dirty"},
		{"prints devel for a build go stamped as devel", "", "(devel)", "devel"},
		{"prints devel for a build with no module version", "", "", "devel"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionOf(tt.set, stampedWith(tt.stamped)); got != tt.want {
				t.Errorf("versionOf(%q) with %q stamped = %q, want %q", tt.set, tt.stamped, got, tt.want)
			}
		})
	}
}

func TestVersionOfIsDevelWithoutBuildInfo(t *testing.T) {
	none := func() (*debug.BuildInfo, bool) { return nil, false }

	if got := versionOf("", none); got != "devel" {
		t.Errorf("versionOf(\"\") with no build info = %q, want devel", got)
	}
}

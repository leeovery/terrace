package flow_test

import (
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Ages read in minutes under an hour, hours under a day, days under two
// weeks but for a whole week, as the frames read seven days, then weeks,
// never rounded up (design/terminal-ui.md, "Times", ls-*).
func TestAgesReadInTheirUnit(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	tests := []struct {
		ago  time.Duration
		want string
	}{
		{0, "0m ago"},
		{40*time.Minute + 59*time.Second, "40m ago"},
		{time.Hour, "1h ago"},
		{19*time.Hour + 59*time.Minute, "19h ago"},
		{day, "1d ago"},
		{3*day + 23*time.Hour, "3d ago"},
		{6*day + 23*time.Hour, "6d ago"},
		{7*day + 10*time.Minute, "1w ago"},
		{8 * day, "8d ago"},
		{13*day + 23*time.Hour, "13d ago"},
		{14 * day, "2w ago"},
		{9*7*day + 6*day, "9w ago"},
		{-time.Minute, "0m ago"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()
			if got := flow.Age(tt.ago); got != tt.want {
				t.Errorf("Age(%v) = %q, want %q", tt.ago, got, tt.want)
			}
		})
	}
}

// Decision 86, rule 4: why a unit waits for the next round names each
// unit it waits on, as a sentence lists them.
func TestWhyAUnitWaitsNamesEachUnitItWaitsOn(t *testing.T) {
	t.Parallel()
	stream, bucket, queue := mustPath(t, "data/stream"), mustPath(t, "data/bucket"), mustPath(t, "data/queue")
	tests := []struct {
		name string
		wait seam.Wait
		want string
	}{
		{"mock outputs", seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{stream}}, "needs data/stream applied first"},
		{"new outputs", seam.Wait{Reason: seam.WaitReasonOutputChange, From: []unit.Path{stream}}, "reads the new outputs of data/stream"},
		{"new outputs of two", seam.Wait{Reason: seam.WaitReasonOutputChange, From: []unit.Path{stream, bucket}},
			"reads the new outputs of data/stream and data/bucket"},
		{"new outputs of three", seam.Wait{Reason: seam.WaitReasonOutputChange, From: []unit.Path{stream, bucket, queue}},
			"reads the new outputs of data/stream, data/bucket and data/queue"},
		{"a dependency", seam.Wait{Reason: seam.WaitReasonDependency, From: []unit.Path{stream}}, "needs data/stream, which waits"},
		{"a dependency on two", seam.Wait{Reason: seam.WaitReasonDependency, From: []unit.Path{stream, bucket}},
			"needs data/stream and data/bucket, which wait"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := flow.Waits(&tt.wait); got != tt.want {
				t.Errorf("waits = %q, want %q", got, tt.want)
			}
		})
	}
}

// mustPath is p as a unit's path.
func mustPath(t *testing.T, p string) unit.Path {
	t.Helper()
	u, err := unit.ParsePath(p)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

package flow_test

import (
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/flow"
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

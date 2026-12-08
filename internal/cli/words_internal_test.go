package cli

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
)

// 86.5: the run's view shows why a sign-in failed on one line: the lead,
// and where the AWS config or one of AWS's files is in the way, the first
// line of what AWS said, made safe for one line, so the profile, the file
// or what in it can't be read isn't lost.
func TestASignInFailureIsOneLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"the AWS config in the way", fmt.Errorf("profile acme-prod-delete: %w", fmt.Errorf("%w: %s", cloud.ErrBadProfile,
			"source profile acme-root not found\n\tin ~/.aws/config")), "terrace can't use the AWS config: source profile acme-root not found"},
		{"one of AWS's files in the way", fmt.Errorf("%w: %s", cloud.ErrUnreadable, "open cache.json:\x1b[31m permission denied\r"),
			"terrace can't read one of AWS's cached files: open cache.json: permission denied"},
		{"anything else, its lead alone", errors.New("the device sign-in failed\nAWS said no"), "the device sign-in failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := oneLine(tt.err, voice{zone: time.UTC}); got != tt.want {
				t.Errorf("oneLine(%q) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

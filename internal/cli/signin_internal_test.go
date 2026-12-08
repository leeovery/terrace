package cli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/handoff"
)

// 5.5.6: what's left after a failed sign-in follows how it failed: a run
// that stopped leaves nothing to say of the approval; a profile that fixes
// the account or role, or names no Identity Center sign-in, leaves the
// approval but no new code that mends it; and the rest, a run not
// listening among them, leave a new code.
func TestWhatsLeftAfterAFailedSignIn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want flow.SignInLeft
	}{
		{"the run hung up", fmt.Errorf("hand off: %w", handoff.ErrHungUp), flow.SignInLeftNothing},
		{"the run not listening", fmt.Errorf("hand off: %w", handoff.ErrNotListening), flow.SignInLeftNewCode},
		{"keys of another account", &handoff.RefusedError{Why: handoff.RefusedAccount}, flow.SignInLeftApproval},
		{"keys of another role", &handoff.RefusedError{Why: handoff.RefusedRole}, flow.SignInLeftApproval},
		{"no Identity Center sign-in", fmt.Errorf("profile acme-prod-delete: %w", cloud.ErrNoDeviceSignIn), flow.SignInLeftApproval},
		{"keys the run couldn't check", &handoff.RefusedError{Why: handoff.RefusedUnchecked}, flow.SignInLeftNewCode},
		{"anything else", errors.New("the network went away"), flow.SignInLeftNewCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := leftAfter(tt.err); got != tt.want {
				t.Errorf("leftAfter(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

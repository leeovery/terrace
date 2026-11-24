package cli

import (
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
)

// A panic behind home is home's error of the state kind, as a panic reading
// a run's record is, so it's reported as terrace failing, not refusing.
func TestAPanicBehindHomeIsAStateError(t *testing.T) {
	t.Parallel()
	err := panicError{value: "logins broke"}
	if kind, ok := errkind.Of(err); !ok || kind != errkind.KindState {
		t.Errorf("errkind.Of(%v) = %q, %v; want %q", err, kind, ok, errkind.KindState)
	}
	if got, want := err.Error(), "home's discovery or logins panicked: logins broke"; got != want {
		t.Errorf("the error reads %q, want %q", got, want)
	}
}

package cli

import (
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/fanout"
)

// A panic behind home is home's error of the state kind, as a panic reading
// a run's record is, so it's reported as terrace failing, not refusing. One
// carried from the logins' own goroutines reads as its value alone, not
// its stack.
func TestAPanicBehindHomeIsAStateError(t *testing.T) {
	t.Parallel()
	for _, value := range []any{"logins broke", &fanout.PanicError{Value: "logins broke", Stack: []byte("goroutine 7 [running]:")}} {
		err := panicError{value: value}
		if kind, ok := errkind.Of(err); !ok || kind != errkind.KindState {
			t.Errorf("errkind.Of(%v) = %q, %v; want %q", err, kind, ok, errkind.KindState)
		}
		if got, want := err.Error(), "home's discovery or logins panicked: logins broke"; got != want {
			t.Errorf("the error reads %q, want %q", got, want)
		}
	}
}

package runner

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

// Beside a run's exit are the errors joined with it, a line apiece, each
// in its own words, those wrapped together by fmt whole. The exit itself
// is none where the run exited by itself, and a signal's end is told in
// its own words.
func TestBesideExitGivesEachErrorButAnExitByItself(t *testing.T) {
	read := errors.New("read its output: input/output error")
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{"an exit alone", errors.Join(&ExitError{Code: 1}, nil), nil},
		{"an exit beside another error", errors.Join(&ExitError{Code: 128}, read), []string{read.Error()}},
		{"errors joined within a join", errors.Join(errors.Join(&ExitError{Code: 1}, read), errors.New("read the report: gone")),
			[]string{read.Error(), "read the report: gone"}},
		{"errors fmt wraps together", fmt.Errorf("%w: %w", ErrFollowFailed, read), []string{ErrFollowFailed.Error() + ": " + read.Error()}},
		{"a signal's end", errors.Join(&ExitError{Code: -1, Err: errors.New("signal: killed")}, nil), []string{"signal: killed"}},
		{"a signal's end in no words of its own", &ExitError{Code: -1}, []string{"exit status -1"}},
		{"an error wrapping an exit", fmt.Errorf("run git: %w", &ExitError{Code: 1}), []string{"run git: exit status 1"}},
		{"none", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BesideExit(tt.err); !slices.Equal(got, tt.want) {
				t.Errorf("BesideExit() = %q, want %q", got, tt.want)
			}
		})
	}
}

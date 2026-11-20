package errjoin_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/errjoin"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// severalError wraps several errors in words of its own.
type severalError struct{ errs []error }

func (e severalError) Error() string   { return "several failed" }
func (e severalError) Unwrap() []error { return e.errs }

// Split gives the errors of a join errors.Join made, of one error or many,
// and none of another error that wraps several, nor of one that wraps one
// or none.
func TestSplitGivesOnlyAJoinsErrors(t *testing.T) {
	a, b := errors.New("a"), errors.New("b")
	tests := []struct {
		name   string
		err    error
		want   []error
		joined bool
	}{
		{"errors joined", errors.Join(a, b), []error{a, b}, true},
		{"one error joined", errors.Join(a), []error{a}, true},
		{"errors joined within a wrapper", fmt.Errorf("both: %w", errors.Join(a, b)), nil, false},
		{"several wrapped by fmt", fmt.Errorf("%w: %w", a, b), nil, false},
		{"several wrapped in words of their own", severalError{errs: []error{a, b}}, nil, false},
		{"one wrapped", fmt.Errorf("one: %w", a), nil, false},
		{"none", a, nil, false},
		{"nil", nil, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, joined := errjoin.Split(tt.err)

			if joined != tt.joined || !slices.Equal(got, tt.want) {
				t.Errorf("Split() = %v, %t; want %v, %t", got, joined, tt.want, tt.joined)
			}
		})
	}
}

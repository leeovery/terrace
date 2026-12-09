package errkind_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

type kindedError struct{ kind errkind.Kind }

func (e kindedError) Error() string      { return string(e.kind) }
func (e kindedError) Kind() errkind.Kind { return e.kind }

func TestOf(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		want   errkind.Kind
		wantOK bool
	}{
		{"kinded", kindedError{errkind.KindConfig}, errkind.KindConfig, true},
		{"wrapped", fmt.Errorf("loading: %w", kindedError{errkind.KindNoRepo}), errkind.KindNoRepo, true},
		{"plain", errors.New("plain"), "", false},
		{"nil", nil, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := errkind.Of(tt.err)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Of(%v) = %q, %v, want %q, %v", tt.err, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// A reason refines one kind alone, so a reason read names its kind too.
func TestEachReasonRefinesOneKind(t *testing.T) {
	refines := map[errkind.Reason]errkind.Kind{}
	for _, k := range errkind.Kinds() {
		for _, r := range errkind.Reasons(k) {
			if other, ok := refines[r]; ok {
				t.Errorf("reason %q refines %q and %q", r, other, k)
			}
			refines[r] = k
		}
	}
}

package unit_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func TestParsePathCleans(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"keeps a clean path", "acme-prod/production", "acme-prod/production"},
		{"drops a leading ./", "./acme-prod/production", "acme-prod/production"},
		{"drops a trailing slash", "acme-prod/production/", "acme-prod/production"},
		{"reads an inner .. inside the root", "acme-prod/x/../production", "acme-prod/production"},
		{"reads the root as .", ".", "."},
		{"reads ./ as the root", "./", "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := unit.ParsePath(tt.in)
			if err != nil {
				t.Fatalf("ParsePath(%q) error = %v", tt.in, err)
			}
			if got.String() != tt.want {
				t.Errorf("ParsePath(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParsePathRefuses(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"an empty path", ""},
		{"an absolute path", "/acme-prod"},
		{"the folder above the root", ".."},
		{"a path climbing out", "../infra/acme-prod"},
		{"a path climbing out after a folder", "acme-prod/../../x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := unit.ParsePath(tt.in)
			if !errors.Is(err, unit.ErrInvalidPath) {
				t.Errorf("ParsePath(%q) = %q, %v, want ErrInvalidPath", tt.in, got, err)
			}
		})
	}
}

func TestPathNamesAndParent(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		names     []string
		parent    string
		hasParent bool
	}{
		{"a nested folder", "acme-prod/production/api", []string{"acme-prod", "production", "api"}, "acme-prod/production", true},
		{"a top-level folder", "acme-prod", []string{"acme-prod"}, ".", true},
		{"the root", ".", nil, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := unit.ParsePath(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got := p.Names(); !slices.Equal(got, tt.names) {
				t.Errorf("ParsePath(%q).Names() = %q, want %q", tt.in, got, tt.names)
			}
			parent, ok := p.Parent()
			if ok != tt.hasParent || parent.String() != tt.parent {
				t.Errorf("ParsePath(%q).Parent() = %q, %v, want %q, %v", tt.in, parent, ok, tt.parent, tt.hasParent)
			}
		})
	}
}

func TestJoinRefusesClimbingOut(t *testing.T) {
	if got, err := unit.Root().Join("../x"); !errors.Is(err, unit.ErrInvalidPath) {
		t.Errorf("Root().Join(%q) = %q, %v, want ErrInvalidPath", "../x", got, err)
	}
}

func TestUnderTakesAFolderAndWhatsBelowIt(t *testing.T) {
	tests := []struct {
		p, base string
		want    bool
	}{
		{"acme-prod/app", "acme-prod", true},
		{"acme-prod", "acme-prod", true},
		{"acme-prod/app", ".", true},
		{".", ".", true},
		{"acme-prod-old/app", "acme-prod", false},
		{"acme-prod", "acme-prod/app", false},
		{".", "acme-prod", false},
	}
	for _, tt := range tests {
		t.Run(tt.p+" under "+tt.base, func(t *testing.T) {
			ps := paths(t, tt.p, tt.base)
			if got := ps[0].Under(ps[1]); got != tt.want {
				t.Errorf("%s.Under(%s) = %t, want %t", tt.p, tt.base, got, tt.want)
			}
		})
	}
}

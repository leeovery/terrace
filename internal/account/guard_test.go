package account_test

import (
	"errors"
	"testing"

	"github.com/leeovery/terrace/internal/account"
)

func TestParseIDRefuses(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"one digit short", "11112222333"},
		{"one digit long", "1111222233334"},
		{"dashes", "1111-2222-3333"},
		{"an empty string", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := account.ParseID(tt.in); !errors.Is(err, account.ErrInvalidID) {
				t.Errorf("ParseID(%q) = %q, %v, want ErrInvalidID", tt.in, got, err)
			}
		})
	}
}

func TestParseGuardFileRefuses(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"an empty name", ""},
		{"a path", "config/account.hcl"},
		{"a Windows path", `config\account.hcl`},
		{"the folder itself", "."},
		{"the folder above", ".."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := account.ParseGuardFile(tt.in); !errors.Is(err, account.ErrInvalidGuardFile) {
				t.Errorf("ParseGuardFile(%q) = %q, %v, want ErrInvalidGuardFile", tt.in, got, err)
			}
		})
	}
}

func TestParseAttributePathRefuses(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"an empty path", ""},
		{"an empty name", "locals..account_id"},
		{"a trailing dot", "locals."},
		{"a name HCL can't hold", "locals.account-id!"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := account.ParseAttributePath(tt.in); !errors.Is(err, account.ErrInvalidAttributePath) {
				t.Errorf("ParseAttributePath(%q) = %v, %v, want ErrInvalidAttributePath", tt.in, got, err)
			}
		})
	}
}

func TestParseAttributePathReadsBackAsWritten(t *testing.T) {
	for _, in := range []string{"account_id", "locals.account_id", "inputs.ids.account_id"} {
		t.Run(in, func(t *testing.T) {
			if got, err := account.ParseAttributePath(in); err != nil || got.String() != in {
				t.Errorf("ParseAttributePath(%q) = %q, %v, want it back", in, got, err)
			}
		})
	}
}

func TestFindRefusesAnIncompleteGuard(t *testing.T) {
	_, err := account.Find(account.Input{Root: openRoot(t, t.TempDir()), Guard: &account.Guard{File: "account.hcl"}})

	if !errors.Is(err, account.ErrIncompleteGuard) {
		t.Errorf("Find with no attribute = %v, want ErrIncompleteGuard", err)
	}
}

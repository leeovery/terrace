package config_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/config"
)

// A profile's name is valid where an AWS config could name it, whatever
// else it holds; only the empty, the edged with spaces and the braced
// aren't.
func TestAProfileNameIsValidWhereAnAWSConfigCouldNameIt(t *testing.T) {
	tests := []struct {
		name config.ProfileName
		want bool
	}{
		{"acme-prod", true},
		{"admin@acme-prod", true},
		{"acme_prod.admin", true},
		{"acme prod", true},
		{"", false},
		{"  ", false},
		{" acme-prod", false},
		{"acme-prod\n", false},
		{"acme-{prod}", false},
		{"{account}", false},
	}
	for _, tt := range tests {
		t.Run(string(tt.name), func(t *testing.T) {
			if got := tt.name.Valid(); got != tt.want {
				t.Errorf("ProfileName(%q).Valid() = %t, want %t", tt.name, got, tt.want)
			}
		})
	}
}

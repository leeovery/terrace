package config_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/config"
)

// A profile's name is valid where an AWS config could name it, whatever
// else it holds; only the empty, the edged with spaces, the braced and
// those holding a control character aren't.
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
		{"acme\nprod", false},
		{"acme\tprod", false},
		{"acme\x1b[31mprod", false},
		{"acme\u0085prod", false},
	}
	for _, tt := range tests {
		t.Run(string(tt.name), func(t *testing.T) {
			if got := tt.name.Valid(); got != tt.want {
				t.Errorf("ProfileName(%q).Valid() = %t, want %t", tt.name, got, tt.want)
			}
		})
	}
}

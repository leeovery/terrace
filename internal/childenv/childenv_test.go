package childenv_test

import (
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/childenv"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func TestOnlyKeepsTheNamedEntries(t *testing.T) {
	environ := []string{"PATH=/usr/bin", "GIT_DIR=/elsewhere", "HOME=/home/acme", "GIT_DIR_X=1"}

	got := childenv.Only(environ, "PATH", "HOME", "GIT_DIR_")

	if want := []string{"PATH=/usr/bin", "HOME=/home/acme"}; !slices.Equal(got, want) {
		t.Errorf("Only(%q) = %q, want %q", environ, got, want)
	}
	if environ[1] != "GIT_DIR=/elsewhere" {
		t.Errorf("Only changed its input to %q", environ)
	}
}

func TestWithSetsEachPairOnce(t *testing.T) {
	environ := []string{"LC_ALL=fr_FR.UTF-8", "PATH=/usr/bin", "LC_ALL=de_DE.UTF-8"}

	got := childenv.With(environ, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")

	if want := []string{"PATH=/usr/bin", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0"}; !slices.Equal(got, want) {
		t.Errorf("With(%q) = %q, want %q", environ, got, want)
	}
}

func TestStrayVariablesAreTheOnesThatRedirectCredentials(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"AWS_PROFILE", true},
		{"AWS_ACCESS_KEY", true},
		{"AWS_SECRET_KEY", true},
		{"AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", true},
		{"AWS_ENDPOINT_URL_S3", true},
		{"AWS_METADATA_URL", true},
		{"AWS_LOGIN_CACHE_DIRECTORY", true},
		{"AWS_STS_ENDPOINT", true},
		{"AWS_IAM_ENDPOINT", true},
		{"AWS_S3_ENDPOINT", true},
		{"AWS_DYNAMODB_ENDPOINT", true},
		{"TG_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN", true},
		{"TERRAGRUNT_IAM_ROLE", true},
		{"TERRAGRUNT_IAM_WEB_IDENTITY_TOKEN", true},
		{"TERRAGRUNT_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN", true},
		{"AWS_REGION", false},
		{"AWS_CA_BUNDLE", false},
		{"HTTPS_PROXY", false},
		{"HOME", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := childenv.IsStrayCredentialVariable(tt.name); got != tt.want {
				t.Errorf("IsStrayCredentialVariable(%q) = %t, want %t", tt.name, got, tt.want)
			}
		})
	}
}

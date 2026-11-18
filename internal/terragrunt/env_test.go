package terragrunt_test

import (
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/terragrunt"
)

func TestCleanEnvironment(t *testing.T) {
	tests := []struct {
		name        string
		environ     []string
		profile     config.ProfileName
		wantVars    []string
		wantRemoved []string
	}{
		{
			name:     "keeps the credentials a run with no profile uses",
			environ:  []string{"PATH=/bin", "AWS_ACCESS_KEY_ID=AKIA", "AWS_PROFILE=acme-shared", "TG_IAM_ASSUME_ROLE=arn"},
			wantVars: []string{"PATH=/bin", "AWS_ACCESS_KEY_ID=AKIA", "AWS_PROFILE=acme-shared", "TG_IAM_ASSUME_ROLE=arn"},
		},
		{
			name:        "takes the stray credentials from a run with a profile, and names it",
			environ:     []string{"PATH=/bin", "AWS_ACCESS_KEY_ID=AKIA", "AWS_PROFILE=acme-shared", "AWS_ENDPOINT_URL_S3=http://s3", "TG_IAM_ASSUME_ROLE=arn"},
			profile:     "acme-prod",
			wantVars:    []string{"PATH=/bin", "AWS_PROFILE=acme-prod"},
			wantRemoved: []string{"AWS_ACCESS_KEY_ID", "AWS_ENDPOINT_URL_S3", "AWS_PROFILE", "TG_IAM_ASSUME_ROLE"},
		},
		{
			name: "passes Terragrunt's tool and download folder, and no other of its variables",
			environ: []string{
				"TG_TF_PATH=tofu", "TERRAGRUNT_TFPATH=tofu", "TG_DOWNLOAD_DIR=/cache", "TERRAGRUNT_DOWNLOAD=/cache",
				"TG_FILTER=./x", "TG_QUEUE_INCLUDE_DIR=x", "TG_NON_INTERACTIVE=false", "TERRAGRUNT_PARALLELISM=1", "TG_OUT_DIR=/plans",
			},
			wantVars:    []string{"TG_TF_PATH=tofu", "TERRAGRUNT_TFPATH=tofu", "TG_DOWNLOAD_DIR=/cache", "TERRAGRUNT_DOWNLOAD=/cache"},
			wantRemoved: []string{"TERRAGRUNT_PARALLELISM", "TG_FILTER", "TG_NON_INTERACTIVE", "TG_OUT_DIR", "TG_QUEUE_INCLUDE_DIR"},
		},
		{
			name: "takes the tool's variables that break parallel runs or change what it runs",
			environ: []string{
				"TF_PLUGIN_CACHE_DIR=/cache", "TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE=1", "TF_DATA_DIR=/data",
				"TF_WORKSPACE=other", "TF_CLI_ARGS=-lock=false", "TF_CLI_ARGS_apply=-auto-approve",
				"TF_VAR_region=eu-west-1", "TF_LOG=info", "TF_IN_AUTOMATION=1",
			},
			wantVars: []string{"TF_VAR_region=eu-west-1", "TF_LOG=info", "TF_IN_AUTOMATION=1"},
			wantRemoved: []string{
				"TF_CLI_ARGS", "TF_CLI_ARGS_apply", "TF_DATA_DIR", "TF_PLUGIN_CACHE_DIR",
				"TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE", "TF_WORKSPACE",
			},
		},
		{
			name:        "takes the git variables that point at another repo",
			environ:     []string{"GIT_DIR=/other/.git", "GIT_WORK_TREE=/other", "GIT_INDEX_FILE=/i", "GIT_SSH_COMMAND=ssh -i k"},
			wantVars:    []string{"GIT_SSH_COMMAND=ssh -i k"},
			wantRemoved: []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE"},
		},
		{
			name:     "keeps the proxy and CA variables",
			environ:  []string{"HTTPS_PROXY=http://proxy", "https_proxy=http://proxy", "NO_PROXY=.internal", "SSL_CERT_FILE=/ca.pem", "AWS_CA_BUNDLE=/ca.pem"},
			profile:  "acme-prod",
			wantVars: []string{"HTTPS_PROXY=http://proxy", "https_proxy=http://proxy", "NO_PROXY=.internal", "SSL_CERT_FILE=/ca.pem", "AWS_CA_BUNDLE=/ca.pem", "AWS_PROFILE=acme-prod"},
		},
		{
			name:        "names a variable taken twice once",
			environ:     []string{"TG_FILTER=./a", "TG_FILTER=./b"},
			wantRemoved: []string{"TG_FILTER"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := terragrunt.CleanEnvironment(tt.environ, tt.profile)

			if !slices.Equal(got.Vars, tt.wantVars) {
				t.Errorf("CleanEnvironment(%q, %q).Vars = %q, want %q", tt.environ, tt.profile, got.Vars, tt.wantVars)
			}
			if !slices.Equal(got.Removed, tt.wantRemoved) {
				t.Errorf("CleanEnvironment(%q, %q).Removed = %q, want %q", tt.environ, tt.profile, got.Removed, tt.wantRemoved)
			}
		})
	}
}

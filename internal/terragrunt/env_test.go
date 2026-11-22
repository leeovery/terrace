package terragrunt_test

import (
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// 6.1.1: an apply that uses the delete sign-in's keys gets them as the
// environment's own credentials, with no profile to win over them, and
// every stray credential its environment held goes. The region the
// profile would have given comes as AWS_REGION, where the environment
// names none of its own.
func TestKeyedEnvironment(t *testing.T) {
	keys := cloud.NewKeys("ASIADELETE", "delete-secret", "delete-token", time.Now().Add(time.Hour))
	environ := []string{"PATH=/bin", "AWS_PROFILE=acme-shared", "AWS_ACCESS_KEY_ID=AKIA", "AWS_SESSION_TOKEN=old", "TG_FILTER=./x"}
	keyVars := []string{"AWS_ACCESS_KEY_ID=ASIADELETE", "AWS_SECRET_ACCESS_KEY=delete-secret", "AWS_SESSION_TOKEN=delete-token"}
	tests := []struct {
		name     string
		environ  []string
		region   cloud.Region
		wantVars []string
	}{
		{"the keys alone, where the profile names no region", environ, "", append([]string{"PATH=/bin"}, keyVars...)},
		{"the profile's region, where the environment names none", environ, "eu-west-1", append(append([]string{"PATH=/bin"}, keyVars...), "AWS_REGION=eu-west-1")},
		{"the environment's own region, as AWS_REGION", append(slices.Clone(environ), "AWS_REGION=us-east-1"), "eu-west-1", append([]string{"PATH=/bin", "AWS_REGION=us-east-1"}, keyVars...)},
		{"the environment's own region, as AWS_DEFAULT_REGION", append(slices.Clone(environ), "AWS_DEFAULT_REGION=us-east-1"), "eu-west-1", append([]string{"PATH=/bin", "AWS_DEFAULT_REGION=us-east-1"}, keyVars...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := terragrunt.KeyedEnvironment(tt.environ, terragrunt.Keyed{Keys: keys, Region: tt.region})

			if !slices.Equal(got.Vars, tt.wantVars) {
				t.Errorf("KeyedEnvironment().Vars = %q, want %q", got.Vars, tt.wantVars)
			}
			if want := []string{"AWS_ACCESS_KEY_ID", "AWS_PROFILE", "AWS_SESSION_TOKEN", "TG_FILTER"}; !slices.Equal(got.Removed, want) {
				t.Errorf("KeyedEnvironment().Removed = %q, want %q", got.Removed, want)
			}
		})
	}
}

func TestCleanEnvironment(t *testing.T) {
	tests := []struct {
		name        string
		environ     []string
		profile     config.ProfileName
		wantVars    []string
		wantRemoved []string
	}{
		{
			name: "keeps the credentials a run with no profile uses, never Terragrunt's role or auth variables",
			environ: []string{
				"PATH=/bin", "AWS_ACCESS_KEY_ID=AKIA", "AWS_PROFILE=acme-shared",
				"TG_IAM_ASSUME_ROLE=arn", "TERRAGRUNT_IAM_ROLE=arn", "TG_AUTH_PROVIDER_CMD=auth",
			},
			wantVars:    []string{"PATH=/bin", "AWS_ACCESS_KEY_ID=AKIA", "AWS_PROFILE=acme-shared"},
			wantRemoved: []string{"TERRAGRUNT_IAM_ROLE", "TG_AUTH_PROVIDER_CMD", "TG_IAM_ASSUME_ROLE"},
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
			name: "takes the tool's variables that break parallel runs, change what it runs, or log",
			environ: []string{
				"TF_PLUGIN_CACHE_DIR=/cache", "TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE=1", "TF_DATA_DIR=/data",
				"TF_WORKSPACE=other", "TF_CLI_ARGS=-lock=false", "TF_CLI_ARGS_apply=-auto-approve",
				"TF_REATTACH_PROVIDERS={}", "TF_CLI_CONFIG_FILE=/rc", "TF_LOG=info", "TF_LOG_PATH=/log", "TF_LOG_PROVIDER=trace",
				"TF_IN_AUTOMATION=1",
			},
			wantVars: []string{"TF_IN_AUTOMATION=1"},
			wantRemoved: []string{
				"TF_CLI_ARGS", "TF_CLI_ARGS_apply", "TF_CLI_CONFIG_FILE", "TF_DATA_DIR", "TF_LOG", "TF_LOG_PATH", "TF_LOG_PROVIDER",
				"TF_PLUGIN_CACHE_DIR", "TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE", "TF_REATTACH_PROVIDERS", "TF_WORKSPACE",
			},
		},
		{
			name: "takes the tool's variables that choose or change its state, not its encryption's keys",
			environ: []string{
				"TERRAFORM_CONFIG=/rc", "TF_CLOUD_ORGANIZATION=acme", "TF_CLOUD_HOSTNAME=app.example.com", "TF_CLOUD_PROJECT=infra",
				"TF_ENCRYPTION=key_provider {}", "TOFU_X_EXPERIMENTAL_RUNTIME=1", "TF_INPUT=0",
			},
			wantVars: []string{"TF_ENCRYPTION=key_provider {}", "TF_INPUT=0"},
			wantRemoved: []string{
				"TERRAFORM_CONFIG", "TF_CLOUD_HOSTNAME", "TF_CLOUD_ORGANIZATION", "TF_CLOUD_PROJECT", "TOFU_X_EXPERIMENTAL_RUNTIME",
			},
		},
		{
			name:        "takes every input given as a variable, which would beat the estate's own",
			environ:     []string{"TF_VAR_account_id=444455556666", "TF_VAR_region=eu-west-1", "TF_VARIABLE=kept"},
			profile:     "acme-prod",
			wantVars:    []string{"TF_VARIABLE=kept", "AWS_PROFILE=acme-prod"},
			wantRemoved: []string{"TF_VAR_account_id", "TF_VAR_region"},
		},
		{
			name: "takes the git variables that point at another repo or give it config, not the person's config files",
			environ: []string{
				"GIT_DIR=/other/.git", "GIT_WORK_TREE=/other", "GIT_INDEX_FILE=/i", "GIT_SSH_COMMAND=ssh -i k",
				"GIT_CONFIG_PARAMETERS='core.worktree'='/other'", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.worktree", "GIT_CONFIG_VALUE_0=/other",
				"GIT_CONFIG_GLOBAL=/home/acme/gitconfig", "GIT_CONFIG_NOSYSTEM=1",
			},
			wantVars: []string{"GIT_SSH_COMMAND=ssh -i k", "GIT_CONFIG_GLOBAL=/home/acme/gitconfig", "GIT_CONFIG_NOSYSTEM=1"},
			wantRemoved: []string{
				"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_VALUE_0",
				"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE",
			},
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

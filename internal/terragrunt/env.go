package terragrunt

import (
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/childenv"
	"github.com/leeovery/terrace/internal/config"
)

// Environment is the whole environment of a Terragrunt run, cleaned from
// terrace's own, and what the cleaning took out of it.
type Environment struct {
	// Vars are the run's variables, NAME=value each.
	Vars []string
	// Removed are the names of terrace's own variables the run doesn't
	// get, sorted, for its record; never their values.
	Removed []string
}

// passedTerragrunt are the TG_ and TERRAGRUNT_ variables a run keeps: the
// OpenTofu or Terraform binary to run, and the folder it downloads modules
// into, each under its current and its older name.
func passedTerragrunt() []string {
	return []string{"TG_TF_PATH", "TERRAGRUNT_TFPATH", "TG_DOWNLOAD_DIR", "TERRAGRUNT_DOWNLOAD"}
}

// removedTools are the OpenTofu and Terraform variables a run never gets:
// those that break parallel runs, and those that change what a command runs
// against or with, the providers it runs, the config it reads, or the
// state it reads and writes: its cloud backend's organization, host and
// project, and OpenTofu's experimental runtime. TERRAFORM_CONFIG is
// TF_CLI_CONFIG_FILE's older name, which OpenTofu 1.12 still reads.
// TF_ENCRYPTION stays: it supplies the keys a state is encrypted with,
// and can't move the state or the account.
func removedTools() []string {
	return []string{
		"TF_PLUGIN_CACHE_DIR", "TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE", "TF_DATA_DIR",
		"TF_WORKSPACE", "TF_CLI_ARGS", "TF_REATTACH_PROVIDERS", "TF_CLI_CONFIG_FILE", "TERRAFORM_CONFIG",
		"TF_CLOUD_ORGANIZATION", "TF_CLOUD_HOSTNAME", "TF_CLOUD_PROJECT",
		"TOFU_X_EXPERIMENTAL_RUNTIME",
	}
}

// removedGit are the git variables that point git at another repo, its
// files or its folders, or give it config of their own.
func removedGit() []string {
	return []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM", "GIT_NAMESPACE",
		"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	}
}

// removedPrefixes begin the names of the rest a run never gets: every
// TF_CLI_ARGS_<command>; every TF_VAR_ input, which Terragrunt never
// overrides with a unit's own inputs, so one left in the environment would
// win over the estate's, its account among them (spec 6.2.2); every TF_LOG
// variable, which writes the tool's own debugging among its diagnostics or
// to a file of its own; and git's numbered config, GIT_CONFIG_KEY_<n> and
// GIT_CONFIG_VALUE_<n>.
func removedPrefixes() []string {
	return []string{"TF_CLI_ARGS_", "TF_VAR_", "TF_LOG", "GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"}
}

// CleanEnvironment is a run's environment, cleaned from environ, terrace's
// own, as the package's doc says. A profile names the AWS profile the run
// uses; the empty one keeps the credentials environ holds.
func CleanEnvironment(environ []string, profile config.ProfileName) Environment {
	var env Environment
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if removed(name, profile) {
			if !slices.Contains(env.Removed, name) {
				env.Removed = append(env.Removed, name)
			}
			continue
		}
		env.Vars = append(env.Vars, kv)
	}
	if profile != "" {
		env.Vars = append(env.Vars, "AWS_PROFILE="+string(profile))
	}
	slices.Sort(env.Removed)
	return env
}

// removed reports whether a run with profile goes without the variable
// called name.
func removed(name string, profile config.ProfileName) bool {
	switch {
	case strings.HasPrefix(name, "TG_"), strings.HasPrefix(name, "TERRAGRUNT_"):
		return !slices.Contains(passedTerragrunt(), name)
	case childenv.IsStrayCredentialVariable(name):
		return profile != ""
	}
	return slices.Contains(removedTools(), name) || slices.Contains(removedGit(), name) ||
		slices.ContainsFunc(removedPrefixes(), func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

package start

import "github.com/leeovery/terrace/internal/progress"

// The parts of a start's checks, in the order they come, as it tells them
// (Input.Tell); a survey tells the first two alone.
const (
	// PartTerragrunt is Terragrunt's own version.
	PartTerragrunt progress.Part = "terragrunt"
	// PartUnits is the repo, its config and the target, and the units
	// under the target with their accounts.
	PartUnits progress.Part = "units"
	// PartLogins is the login of each profile the run uses, and the
	// account guard.
	PartLogins progress.Part = "logins"
	// PartConfig is the units' config, their tools' versions, and the
	// units found again under the plan profile's environment.
	PartConfig progress.Part = "config"
)

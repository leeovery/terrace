// Package lists gathers what the lists print that no run holds (spec
// 8.2.3): each unit's outputs (3.1.7), the units under a folder with their
// tiers, last applies, drift and the runs that hold them (3.1.17), and each
// account's login, delete sign-in and write access (3.1.16). Each reads
// what the tools, the cloud and the kept runs say; none starts a run or
// keeps a record of its own.
package lists

import (
	"context"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Surveyor makes a run's first checks of a folder, as start.Starter does.
type Surveyor interface {
	Survey(ctx context.Context, in start.SurveyInput) (start.Survey, error)
	Read(ctx context.Context, in start.SurveyInput) (start.Read, error)
}

// Terragrunt is what the lists ask of Terragrunt, as terragrunt.Client
// answers it.
type Terragrunt interface {
	Outputs(ctx context.Context, in terragrunt.OutputsInput) (map[unit.Path][]terragrunt.Output, error)
	Excluded(ctx context.Context, in terragrunt.ExcludedInput) ([]unit.Path, error)
}

// Lister gathers the lists.
type Lister struct {
	Surveyor   Surveyor
	Terragrunt Terragrunt
	// Cloud answers the logins, the AWS config's profiles and the
	// write-access check, which a cloud.Daily asks at most once a day.
	Cloud cloud.Cloud
	// Records says where runs are recorded, as a start's Records does.
	Records record.Config
}

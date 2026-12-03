// Package lists gathers what the lists print that no run holds (spec
// 8.2.3): each unit's outputs (3.1.7), the units under a folder with their
// tiers, last applies, drift and the runs that hold them (3.1.17), and each
// account's logins, delete sign-ins and write access (3.1.16). Each reads
// what the tools, the cloud and the kept runs say; none starts a run or
// keeps a record of its own.
package lists

import (
	"context"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Surveyor makes a start's checks of a folder, as start.Starter does.
type Surveyor interface {
	Survey(ctx context.Context, in start.SurveyInput) (start.Survey, error)
	Read(ctx context.Context, in start.SurveyInput) (start.Read, error)
}

// Terragrunt is what the lists ask of Terragrunt, as terragrunt.Client
// answers it.
type Terragrunt interface {
	Outputs(ctx context.Context, in terragrunt.OutputsInput) ([]terragrunt.UnitOutputs, error)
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

// The parts of the lists' own work, as they tell them; their checks' are
// start's.
const (
	// PartProfileLogins is, without the account guard, each everyday
	// profile's login, its count the profiles; with the guard, accounts
	// tells its logins as start.PartLogins, its count the accounts.
	PartProfileLogins progress.Part = "profile_logins"
	// PartWriteAccess is each account's write access and delete sign-ins,
	// its count the accounts, or without the guard the everyday profiles.
	PartWriteAccess progress.Part = "write_access"
	// PartOutputs is the units' outputs read, its count the units.
	PartOutputs progress.Part = "outputs"
)

// RefusedError is a list refused before it read anything, by the check of
// a start's that refused it, whose error Err is (spec 3.5.4).
type RefusedError struct {
	Err error
	// Accounts are the accounts the units under its folder expect, as a
	// start's are, where its units were found.
	Accounts map[unit.Path]account.Account
}

func (e *RefusedError) Error() string { return e.Err.Error() }
func (e *RefusedError) Unwrap() error { return e.Err }

// refused is err, a start's check refusing a list, as a *RefusedError.
func refused(err error, accounts map[unit.Path]account.Account) error {
	return &RefusedError{Err: err, Accounts: accounts}
}

// ReadError is a read Terragrunt failed once every check passed, before
// any unit. It started, so it's a failure, never a refusal (spec 3.5.2),
// whatever its kind.
type ReadError struct {
	Err error
}

func (e *ReadError) Error() string { return e.Err.Error() }
func (e *ReadError) Unwrap() error { return e.Err }

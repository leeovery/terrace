package lists

import (
	"context"
	"slices"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Unit is a unit as ls lists it (spec 3.4.14): its tier, whether its
// exclude block leaves it out of a plan, and what the kept runs say of it.
type Unit struct {
	Path     unit.Path
	Tier     config.TierName
	Excluded bool
	runs.History
}

// Units lists the units under in's folder, as a run's discovery finds them,
// a stack's generated units among them (spec 2.S9), each with the tier its
// path takes and its history in the kept runs, which are read, never a new
// plan.
func (l Lister) Units(ctx context.Context, in start.SurveyInput) ([]Unit, error) {
	sv, err := l.Surveyor.Survey(ctx, in)
	if err != nil {
		return nil, err
	}
	excluded, err := l.Terragrunt.Excluded(ctx, terragrunt.ExcludedInput{
		Root: sv.Root, Units: sv.Paths(), Command: string(config.VerbPlan),
	})
	if err != nil {
		return nil, err
	}
	store, err := record.Open(l.Records.For(sv.Identity, sv.Config))
	if err != nil {
		return nil, err
	}
	histories, err := runs.Histories(ctx, store, sv.Paths())
	if err != nil {
		return nil, err
	}
	out := make([]Unit, len(sv.Units))
	for i, u := range sv.Paths() {
		out[i] = Unit{
			Path: u, Tier: sv.Config.TierFor(u).Name, Excluded: slices.Contains(excluded, u), History: histories[u],
		}
	}
	return out, nil
}

package lists

import (
	"context"
	"slices"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Outputs are each unit's outputs under a folder.
type Outputs struct {
	// Units are the units read, in the order a run takes them.
	Units []UnitOutputs
	// Excluded are the units whose exclude blocks leave them out of output,
	// which aren't read (spec 2.6.4).
	Excluded []unit.Path
}

// UnitOutputs are a unit's outputs, sorted by name: a sensitive one has no
// value (spec 3.4.15).
type UnitOutputs struct {
	Unit    unit.Path
	Outputs []terragrunt.Output
}

// Outputs reads each output of the units under in's folder (spec 3.1.7),
// with the plan profile (6.1.2) and the tiers' output_args (2.3.9), once
// the checks a plan makes before its units run pass. It's a read, not a
// run: it gets no code and no record.
func (l Lister) Outputs(ctx context.Context, in start.SurveyInput) (Outputs, error) {
	r, err := l.Surveyor.Read(ctx, in)
	if err != nil {
		return Outputs{}, err
	}
	profile := r.Policy.Profiles[config.PhasePlan]
	excluded, err := l.Terragrunt.Excluded(ctx, terragrunt.ExcludedInput{
		Root: r.Root, Units: r.Paths(), Profile: profile, Command: string(config.VerbOutput),
	})
	if err != nil {
		return Outputs{}, err
	}
	reading := slices.DeleteFunc(r.Paths(), func(u unit.Path) bool { return slices.Contains(excluded, u) })
	read, err := l.Terragrunt.Outputs(ctx, terragrunt.OutputsInput{
		Root: r.Root, Units: reading, Profile: profile, Args: r.Policy.OutputArgs,
	})
	if err != nil {
		return Outputs{}, err
	}
	out := Outputs{Units: make([]UnitOutputs, len(reading)), Excluded: excluded}
	for i, u := range reading {
		out.Units[i] = UnitOutputs{Unit: u, Outputs: read[u]}
	}
	return out, nil
}

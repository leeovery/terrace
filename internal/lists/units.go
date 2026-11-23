package lists

import (
	"context"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// Unit is a unit as ls lists it (spec 3.4.14): its tier, and what the kept
// runs say of it, Terragrunt's leaving it out among it.
type Unit struct {
	Path unit.Path
	Tier config.TierName
	runs.History
}

// Listing is what a list of a folder gathers of it: the folder, Target, as
// a path from the root, found as a run's target is; the repo's name, as its
// identity gives it, which every clone shares; and what of each of its units
// the list gathers.
type Listing[T any] struct {
	Target   unit.Path
	RootName string
	Units    []T
}

// Units lists the units under in's folder, as a run's discovery finds them,
// a stack's generated units among them (spec 2.S9), each with the tier its
// path takes and its history in the kept runs, which are read, never a new
// plan. A check that refuses the list is a *RefusedError.
func (l Lister) Units(ctx context.Context, in start.SurveyInput) (Listing[Unit], error) {
	sv, err := l.Surveyor.Survey(ctx, in)
	if err != nil {
		return Listing[Unit]{}, refused(err, nil)
	}
	store, err := record.Open(l.Records.For(sv.Identity, sv.Config))
	if err != nil {
		return Listing[Unit]{}, err
	}
	histories, err := runs.Histories(ctx, store, sv.Paths())
	if err != nil {
		return Listing[Unit]{}, err
	}
	out := Listing[Unit]{Target: sv.Target, RootName: sv.Identity.Name(), Units: make([]Unit, len(sv.Units))}
	for i, u := range sv.Paths() {
		out.Units[i] = Unit{Path: u, Tier: sv.Config.TierFor(u).Name, History: histories[u]}
	}
	return out, nil
}

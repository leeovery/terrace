package engine

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

func at(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The rules a unit waits by (4.3.5–4.3.8), with Terragrunt's dependency
// list and its word of each mock read: a unit waits for mocks of a unit of
// the run, for a dependency planned in the round that changes an output,
// and for a dependency that waits; a unit mocked from outside the run never
// waits, and neither does a unit for its sake; a unit reading a mocked
// unit's mock outputs is mocked too.
func TestWaitsOfFollowTheRules(t *testing.T) {
	a, b, c, x := at(t, "acme-prod/production/a"), at(t, "acme-prod/production/b"), at(t, "acme-prod/production/c"), at(t, "acme-shared/shared/x")
	changes := plan.Unit{Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "terraform_data.x"}}}
	outputs := plan.Unit{Changes: changes.Changes, Outputs: []string{"endpoint"}}
	tests := []struct {
		name       string
		units      []terragrunt.Unit
		planned    map[unit.Path]plan.Unit
		results    map[unit.Path]terragrunt.Result
		wantWaits  map[unit.Path]seam.Wait
		wantMocked map[unit.Path]seam.Mocks
	}{
		{
			name:    "no unit changes an output",
			units:   []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}},
			planned: map[unit.Path]plan.Unit{a: changes, b: changes},
		},
		{
			name:      "mocks of a unit of the run",
			units:     []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}},
			planned:   map[unit.Path]plan.Unit{a: changes, b: changes},
			results:   map[unit.Path]terragrunt.Result{b: {MockFrom: []unit.Path{a}}},
			wantWaits: map[unit.Path]seam.Wait{b: {Reason: seam.WaitReasonMockOutputs, From: []unit.Path{a}}},
		},
		{
			name:      "a dependency changes an output",
			units:     []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}},
			planned:   map[unit.Path]plan.Unit{a: outputs, b: {}},
			wantWaits: map[unit.Path]seam.Wait{b: {Reason: seam.WaitReasonOutputChange, From: []unit.Path{a}}},
		},
		{
			name:    "a dependency the round didn't plan",
			units:   []terragrunt.Unit{{Path: b, Dependencies: []unit.Path{a}}},
			planned: map[unit.Path]plan.Unit{b: changes},
		},
		{
			name:    "a dependency waits",
			units:   []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}, {Path: c, Dependencies: []unit.Path{b}}},
			planned: map[unit.Path]plan.Unit{a: changes, b: changes, c: changes},
			results: map[unit.Path]terragrunt.Result{b: {MockFrom: []unit.Path{a}}},
			wantWaits: map[unit.Path]seam.Wait{
				b: {Reason: seam.WaitReasonMockOutputs, From: []unit.Path{a}},
				c: {Reason: seam.WaitReasonDependency, From: []unit.Path{b}},
			},
		},
		{
			name:    "a waiting dependency that changes an output",
			units:   []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}, {Path: c, Dependencies: []unit.Path{b}}},
			planned: map[unit.Path]plan.Unit{a: changes, b: outputs, c: changes},
			results: map[unit.Path]terragrunt.Result{b: {MockFrom: []unit.Path{a}}},
			wantWaits: map[unit.Path]seam.Wait{
				b: {Reason: seam.WaitReasonMockOutputs, From: []unit.Path{a}},
				c: {Reason: seam.WaitReasonDependency, From: []unit.Path{b}},
			},
		},
		{
			name:       "mocks of a unit outside the run",
			units:      []terragrunt.Unit{{Path: b, Dependencies: []unit.Path{x}}, {Path: c, Dependencies: []unit.Path{b}}},
			planned:    map[unit.Path]plan.Unit{b: outputs, c: changes},
			results:    map[unit.Path]terragrunt.Result{b: {MockFrom: []unit.Path{x}}},
			wantMocked: map[unit.Path]seam.Mocks{b: {Units: []unit.Path{x}}},
		},
		{
			name:       "mocks of a folder outside the root",
			units:      []terragrunt.Unit{{Path: b}},
			planned:    map[unit.Path]plan.Unit{b: changes},
			results:    map[unit.Path]terragrunt.Result{b: {MockOutside: []string{"/home/acme/shared/vpc"}}},
			wantMocked: map[unit.Path]seam.Mocks{b: {Folders: []string{"/home/acme/shared/vpc"}}},
		},
		{
			name:       "mocks of a unit of the run and one outside it",
			units:      []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a, x}}},
			planned:    map[unit.Path]plan.Unit{a: changes, b: changes},
			results:    map[unit.Path]terragrunt.Result{b: {MockFrom: []unit.Path{a, x}}},
			wantMocked: map[unit.Path]seam.Mocks{b: {Units: []unit.Path{x}}},
		},
		{
			name:       "mocks of a mocked unit of the run, whatever the order",
			units:      []terragrunt.Unit{{Path: c, Dependencies: []unit.Path{b}}, {Path: b, Dependencies: []unit.Path{x}}},
			planned:    map[unit.Path]plan.Unit{b: outputs, c: changes},
			results:    map[unit.Path]terragrunt.Result{b: {MockFrom: []unit.Path{x}}, c: {MockFrom: []unit.Path{b}}},
			wantMocked: map[unit.Path]seam.Mocks{b: {Units: []unit.Path{x}}, c: {Units: []unit.Path{b}}},
		},
		{
			name:       "mocks of a mocked unit and of one that applies",
			units:      []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{x}}, {Path: c, Dependencies: []unit.Path{a, b}}},
			planned:    map[unit.Path]plan.Unit{a: changes, b: changes, c: changes},
			results:    map[unit.Path]terragrunt.Result{b: {MockFrom: []unit.Path{x}}, c: {MockFrom: []unit.Path{a, b}}},
			wantMocked: map[unit.Path]seam.Mocks{b: {Units: []unit.Path{x}}, c: {Units: []unit.Path{b}}},
		},
		{
			name:    "a unit the round didn't plan",
			units:   []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}},
			planned: map[unit.Path]plan.Unit{a: outputs},
		},
		{
			name:       "mocks of a unit of the run its exclude block left out",
			units:      []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}, {Path: c, Dependencies: []unit.Path{b}}},
			planned:    map[unit.Path]plan.Unit{b: outputs, c: changes},
			results:    map[unit.Path]terragrunt.Result{a: {Status: terragrunt.StatusExcluded}, b: {MockFrom: []unit.Path{a}}, c: {MockFrom: []unit.Path{b}}},
			wantMocked: map[unit.Path]seam.Mocks{b: {Units: []unit.Path{a}}, c: {Units: []unit.Path{b}}},
		},
		{
			name:       "mocks of a unit of the run whose error was ignored",
			units:      []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}},
			planned:    map[unit.Path]plan.Unit{b: changes},
			results:    map[unit.Path]terragrunt.Result{a: {Status: terragrunt.StatusErrorIgnored}, b: {MockFrom: []unit.Path{a}}},
			wantMocked: map[unit.Path]seam.Mocks{b: {Units: []unit.Path{a}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mayApply := func(p unit.Path) bool { return p != x }

			waits, mocked := waitsOf(tt.units, tt.planned, tt.results, mayApply)

			if !maps.EqualFunc(waits, tt.wantWaits, func(g, w seam.Wait) bool { return reflect.DeepEqual(g, w) }) {
				t.Errorf("waits = %+v, want %+v", waits, tt.wantWaits)
			}
			if !maps.EqualFunc(mocked, tt.wantMocked, func(g, w seam.Mocks) bool { return reflect.DeepEqual(g, w) }) {
				t.Errorf("mocked = %+v, want %+v", mocked, tt.wantMocked)
			}
		})
	}
}

// 4.5.7: the rounds still to come are the longest chain of waiting units,
// each depending on the one before.
func TestLayersAreTheLongestChainOfWaitingUnits(t *testing.T) {
	a, b, c, d := at(t, "acme-prod/production/a"), at(t, "acme-prod/production/b"), at(t, "acme-prod/production/c"), at(t, "acme-prod/production/d")
	units := []terragrunt.Unit{{Path: a}, {Path: b, Dependencies: []unit.Path{a}}, {Path: c, Dependencies: []unit.Path{b}}, {Path: d, Dependencies: []unit.Path{a}}}
	wait := seam.Wait{Reason: seam.WaitReasonDependency}
	tests := []struct {
		name    string
		waiting []unit.Path
		want    int
	}{
		{"none waits", nil, 0},
		{"one waits", []unit.Path{b}, 1},
		{"two side by side", []unit.Path{b, d}, 1},
		{"a chain of two", []unit.Path{b, c}, 2},
		{"a chain of two beside one", []unit.Path{b, c, d}, 2},
		{"a chain broken by a unit that doesn't wait", []unit.Path{a, c}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			waits := map[unit.Path]seam.Wait{}
			for _, u := range tt.waiting {
				waits[u] = wait
			}
			if got := layers(units, waits); got != tt.want {
				t.Errorf("layers(%v) = %d, want %d", slices.Collect(maps.Keys(waits)), got, tt.want)
			}
		})
	}
}

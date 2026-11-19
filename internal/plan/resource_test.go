package plan_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
)

// 7.6.3, 3.4.12: a resource in full holds every attribute either side of
// its change holds, the sensitive one with neither value, as its masked
// copy keeps it.
func TestReadResourceGivesEveryAttribute(t *testing.T) {
	u := readFile(t, "tofu/sensitive.json", plan.DataHolding{})

	got, ok, err := plan.ReadResource(mustPath(t, testUnit), u.Masked, "terraform_data.whole", "")

	if err != nil || !ok {
		t.Fatalf("ReadResource(terraform_data.whole) = %v, %v, want it", ok, err)
	}
	var names []string
	for _, a := range got.Attributes {
		names = append(names, a.Name)
	}
	if want := []string{"id", "input", "output", "triggers_replace"}; !slices.Equal(names, want) {
		t.Errorf("ReadResource() attributes = %v, want %v", names, want)
	}
	input := got.Attributes[slices.IndexFunc(got.Attributes, func(a seam.Attribute) bool { return a.Name == "input" })]
	if !input.Sensitive || len(input.Before) != 0 || len(input.After) != 0 {
		t.Errorf("ReadResource() input = %+v, want sensitive, with neither value", input)
	}
	id := got.Attributes[0]
	if id.Sensitive || len(id.Before) == 0 || string(id.Before) != string(id.After) {
		t.Errorf("ReadResource() id = %+v, want its value, the same before and after", id)
	}
}

// 7.5.1, 7.5.4: no value the plan marks sensitive reaches a resource in
// full. terraform_data's output copies its input unmarked, which shows, as
// OpenTofu shows it; the planned input, marked, is nowhere.
func TestReadResourceHoldsNoMarkedValue(t *testing.T) {
	u := readFile(t, "tofu/sensitive.json", plan.DataHolding{})
	for _, c := range u.Changes {
		t.Run(c.Address, func(t *testing.T) {
			got, ok, err := plan.ReadResource(mustPath(t, testUnit), u.Masked, c.Address, c.Deposed)
			if err != nil || !ok {
				t.Fatalf("ReadResource(%s) = %v, %v, want it", c.Address, ok, err)
			}
			for _, a := range got.Attributes {
				for _, side := range []string{string(a.Before), string(a.After)} {
					if strings.Contains(side, secondSecret) || a.Name == "input" && strings.Contains(side, firstSecret) {
						t.Errorf("ReadResource(%s) attribute %s holds a marked value: %s", c.Address, a.Name, side)
					}
				}
			}
		})
	}
}

// The resource's change is the one Read gives of the plan, but for its
// attributes: every one, not those alone that change.
func TestReadResourceGivesTheChangeReadGives(t *testing.T) {
	u := readFile(t, "tofu/deposed.json", plan.DataHolding{})
	for _, want := range u.Changes {
		t.Run(want.Address+want.Deposed, func(t *testing.T) {
			got, ok, err := plan.ReadResource(mustPath(t, testUnit), u.Masked, want.Address, want.Deposed)
			if err != nil || !ok {
				t.Fatalf("ReadResource(%s %s) = %v, %v, want it", want.Address, want.Deposed, ok, err)
			}
			got.Attributes, want.Attributes = nil, nil
			if !equalChanges(got, want) {
				t.Errorf("ReadResource(%s %s) = %+v, want %+v", want.Address, want.Deposed, got, want)
			}
		})
	}
}

func TestReadResourceOfAResourceThePlanDoesntChange(t *testing.T) {
	u := readFile(t, "tofu/sensitive.json", plan.DataHolding{})

	_, ok, err := plan.ReadResource(mustPath(t, testUnit), u.Masked, "terraform_data.elsewhere", "")

	if ok || err != nil {
		t.Errorf("ReadResource(terraform_data.elsewhere) = %v, %v, want none", ok, err)
	}
}

func TestReadResourceRefusesWhatIsntPlanJSON(t *testing.T) {
	_, _, err := plan.ReadResource(mustPath(t, testUnit), []byte(`{"format_version":"2.0"}`), "terraform_data.whole", "")

	if !errors.Is(err, plan.ErrUnknownFormat) {
		t.Errorf("ReadResource(format 2.0) error = %v, want ErrUnknownFormat", err)
	}
}

func equalChanges(a, b seam.Change) bool {
	return a.Kind == b.Kind && a.Address == b.Address && a.Deposed == b.Deposed && a.From == b.From &&
		a.Imports == b.Imports && a.Why == b.Why
}

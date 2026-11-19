package plan_test

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// The secrets testdata/tofu/sensitive.json plants: the first applied, the
// second planned.
const (
	firstSecret  = "FIRST-SECRET-a1"
	secondSecret = "SECOND-SECRET-b2"
)

// testUnit is the unit every test's plan is read for.
const testUnit = "acme-prod/production/api/eu-west-1/database"

func mustPath(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func read(t *testing.T, data []byte, holding plan.DataHolding) plan.Unit {
	t.Helper()
	u, err := plan.Read(mustPath(t, testUnit), data, holding)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	return u
}

func readFile(t *testing.T, name string, holding plan.DataHolding) plan.Unit {
	t.Helper()
	return read(t, readFixture(t, name), holding)
}

// assertAbsent fails where the secret s survives anywhere in what u says:
// its masked JSON, a member's name or value alike, or an attribute's name
// or value.
func assertAbsent(t *testing.T, u plan.Unit, s string) {
	t.Helper()
	if bytes.Contains(u.Masked, []byte(s)) {
		t.Errorf("the masked plan holds %q:\n%s", s, u.Masked)
	}
	for _, c := range u.Changes {
		for _, a := range c.Attributes {
			if strings.Contains(a.Name, s) || bytes.Contains(a.Before, []byte(s)) || bytes.Contains(a.After, []byte(s)) {
				t.Errorf("%s's attribute %s holds %q: %s → %s", c.Address, a.Name, s, a.Before, a.After)
			}
		}
	}
}

// factsDiffer says how again, read from u's masked copy, gives other facts
// than u, read from raw, and nothing where they're the same. The masked
// copy can't tell apart what reads alike masked, so:
//
//   - an attribute or output again leaves out is the same where its sides
//     differ in raw but read alike masked, unless it forces a replacement;
//   - an attribute's drift, and its resource's drift flag, are the same
//     where masking changes whether what makes it reads alike: the drift's
//     before and after, or the drift's after and the change's.
func factsDiffer(t *testing.T, raw []byte, u, again plan.Unit) string {
	t.Helper()
	var diffs []string
	if g, w := changeLines(again.Changes), changeLines(u.Changes); !slices.Equal(g, w) {
		return fmt.Sprintf("masked copy's changes = %q, want %q", g, w)
	}
	plans := [2]any{decodeAny(t, raw), decodeAny(t, u.Masked)}
	excused := map[string]bool{}
	for i, c := range u.Changes {
		d, excuse := attributesDiffer(readBack{plans, c}, again.Changes[i])
		diffs = append(diffs, d...)
		if excuse {
			excused[c.Address] = true
		}
	}
	for _, name := range u.Outputs {
		if !slices.Contains(again.Outputs, name) && !readsAlikeMasked(plans, []any{"output_changes", name, "before"}, []any{"output_changes", name, "after"}) {
			diffs = append(diffs, "masked copy leaves out output "+name)
		}
	}
	for _, name := range again.Outputs {
		if !slices.Contains(u.Outputs, name) {
			diffs = append(diffs, "masked copy adds output "+name)
		}
	}
	if g, w := flagLines(withoutDrift(again.Flags, excused)), flagLines(withoutDrift(u.Flags, excused)); !slices.Equal(g, w) {
		diffs = append(diffs, fmt.Sprintf("masked copy's flags = %q, want %q", g, w))
	}
	if again.Totals() != u.Totals() || again.Deletes() != u.Deletes() {
		diffs = append(diffs, fmt.Sprintf("masked copy's totals = %+v, deletes %v, want %+v, %v",
			again.Totals(), again.Deletes(), u.Totals(), u.Deletes()))
	}
	return strings.Join(diffs, "\n")
}

// readBack is a change read from a raw plan, beside the raw plan and its
// masked copy.
type readBack struct {
	plans [2]any
	want  seam.Change
}

func (r readBack) change(side string, name string) []any {
	return []any{"resource_changes", resourceChangeIndex(r.plans[0], "resource_changes", r.want), "change", side, name}
}

func (r readBack) drift(side string, name string) []any {
	return []any{"resource_drift", resourceChangeIndex(r.plans[0], "resource_drift", r.want), "change", side, name}
}

// hidden reports whether the attribute name changes in raw but reads alike
// masked.
func (r readBack) hidden(name string) bool {
	return readsAlikeMasked(r.plans, r.change("before", name), r.change("after", name))
}

// driftMasked reports whether masking changes whether the drift of the
// attribute name, or its putting back, reads alike: it hides what differs,
// or, where the marks of a list's elements differ by side, which no other
// side's marks follow into, tells apart what's alike.
func (r readBack) driftMasked(name string) bool {
	return alikeChanges(r.plans, r.drift("before", name), r.drift("after", name)) ||
		alikeChanges(r.plans, r.drift("after", name), r.change("after", name))
}

// driftExcused reports whether masking changes the drift of any attribute
// of the change, as Read gives it from raw or from the masked copy.
func (r readBack) driftExcused(got seam.Change) bool {
	for _, a := range slices.Concat(r.want.Attributes, got.Attributes) {
		if r.driftMasked(a.Name) {
			return true
		}
	}
	return false
}

// attributesDiffer says how got's attributes differ from those r reads, and
// whether the resource's drift flag is excused: an attribute left out is
// hidden, or masking changes a drift.
func attributesDiffer(r readBack, got seam.Change) ([]string, bool) {
	var diffs []string
	excuse := r.driftExcused(got)
	byName := map[string]seam.Attribute{}
	for _, a := range got.Attributes {
		byName[a.Name] = a
	}
	for _, w := range r.want.Attributes {
		g, ok := byName[w.Name]
		delete(byName, w.Name)
		switch {
		case !ok && w.Why != seam.AttributeWhyForcesReplacement && r.hidden(w.Name):
			excuse = true
		case !ok:
			diffs = append(diffs, fmt.Sprintf("masked copy's %s leaves out attribute %s", r.want.Address, w.Name))
		case driftOnly(g.Why, w.Why) && r.driftMasked(w.Name):
			g.Why = w.Why
			fallthrough
		default:
			if !reflect.DeepEqual(g, w) {
				diffs = append(diffs, fmt.Sprintf("masked copy's %s attribute = %s, want %s", r.want.Address, attributeLine(g), attributeLine(w)))
			}
		}
	}
	for name := range byName {
		diffs = append(diffs, fmt.Sprintf("masked copy's %s adds attribute %s", r.want.Address, name))
	}
	return diffs, excuse
}

// driftOnly reports whether a and b differ only in a drift.
func driftOnly(a, b seam.AttributeWhy) bool {
	return a == "" && b == seam.AttributeWhyDrift || a == seam.AttributeWhyDrift && b == ""
}

func attributeLine(a seam.Attribute) string {
	return fmt.Sprintf("{%s %s → %s sensitive=%v known-after-apply=%v why=%q}",
		a.Name, a.Before, a.After, a.Sensitive, a.KnownAfterApply, a.Why)
}

// withoutDrift are flags less the drift of the resources excused names.
func withoutDrift(flags []seam.Flag, excused map[string]bool) []seam.Flag {
	return slices.DeleteFunc(slices.Clone(flags), func(f seam.Flag) bool {
		return f.Kind == seam.FlagKindDrift && excused[f.Address]
	})
}

// readsAlikeMasked reports whether the values at a and b differ in the raw
// plan but read alike in its masked copy.
func readsAlikeMasked(plans [2]any, a, b []any) bool {
	return !alike(plans[0], a, b) && alike(plans[1], a, b)
}

// alikeChanges reports whether the values at a and b read alike in one of
// the raw plan and its masked copy, and not the other.
func alikeChanges(plans [2]any, a, b []any) bool {
	return alike(plans[0], a, b) != alike(plans[1], a, b)
}

func alike(p any, a, b []any) bool { return reflect.DeepEqual(walkPath(p, a), walkPath(p, b)) }

// resourceChangeIndex is where c stands in the plan's list of resource
// changes or drift, -1 where it's not there.
func resourceChangeIndex(plan any, list string, c seam.Change) int {
	changes, _ := walkPath(plan, []any{list}).([]any)
	for i, rc := range changes {
		obj, _ := rc.(map[string]any)
		address, _ := obj["address"].(string)
		deposed, _ := obj["deposed"].(string)
		if address == c.Address && deposed == c.Deposed {
			return i
		}
	}
	return -1
}

func walkPath(v any, path []any) any {
	for _, step := range path {
		switch step := step.(type) {
		case string:
			obj, _ := v.(map[string]any)
			v = obj[step]
		case int:
			arr, _ := v.([]any)
			if step < 0 || step >= len(arr) {
				return nil
			}
			v = arr[step]
		}
	}
	return v
}

func decodeAny(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return v
}

// at is the value at path in the JSON doc, each step a member's name or an
// element's index, nil where there's none.
func at(t *testing.T, doc []byte, path ...string) any {
	t.Helper()
	var tree any
	if err := json.Unmarshal(doc, &tree); err != nil {
		t.Fatal(err)
	}
	for _, step := range path {
		switch node := tree.(type) {
		case map[string]any:
			tree = node[step]
		case []any:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(node) {
				return nil
			}
			tree = node[i]
		default:
			return nil
		}
	}
	return tree
}

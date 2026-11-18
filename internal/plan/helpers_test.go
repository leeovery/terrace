package plan_test

import (
	"bytes"
	"encoding/json/jsontext"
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
// than u, read from raw, and nothing where they're the same. An attribute
// or an output again leaves out is the same where its sides differ in raw
// but read alike masked.
func factsDiffer(t *testing.T, raw []byte, u, again plan.Unit) string {
	t.Helper()
	var diffs []string
	if g, w := changeLines(again.Changes), changeLines(u.Changes); !slices.Equal(g, w) {
		return fmt.Sprintf("masked copy's changes = %q, want %q", g, w)
	}
	plans := [2]any{decodeAny(t, raw), decodeAny(t, u.Masked)}
	for i, c := range u.Changes {
		at := []any{"resource_changes", resourceChangeIndex(plans[0], c)}
		diffs = append(diffs, attributesDiffer(plans, at, c, again.Changes[i])...)
	}
	for _, name := range u.Outputs {
		if !slices.Contains(again.Outputs, name) && !hiddenChange(plans, []any{"output_changes", name}) {
			diffs = append(diffs, "masked copy leaves out output "+name)
		}
	}
	for _, name := range again.Outputs {
		if !slices.Contains(u.Outputs, name) {
			diffs = append(diffs, "masked copy adds output "+name)
		}
	}
	if g, w := flagLines(again.Flags), flagLines(u.Flags); !slices.Equal(g, w) {
		diffs = append(diffs, fmt.Sprintf("masked copy's flags = %q, want %q", g, w))
	}
	if again.Totals() != u.Totals() || again.Deletes() != u.Deletes() {
		diffs = append(diffs, fmt.Sprintf("masked copy's totals = %+v, deletes %v, want %+v, %v",
			again.Totals(), again.Deletes(), u.Totals(), u.Deletes()))
	}
	return strings.Join(diffs, "\n")
}

func attributesDiffer(plans [2]any, at []any, want, got seam.Change) []string {
	var diffs []string
	byName := map[string]seam.Attribute{}
	for _, a := range got.Attributes {
		byName[a.Name] = a
	}
	for _, w := range want.Attributes {
		g, ok := byName[w.Name]
		delete(byName, w.Name)
		switch {
		case !ok && !hiddenChange(plans, append(slices.Clone(at), "change"), w.Name):
			diffs = append(diffs, fmt.Sprintf("masked copy's %s leaves out attribute %s", want.Address, w.Name))
		case ok && (g.Sensitive != w.Sensitive || g.KnownAfterApply != w.KnownAfterApply || g.Why != w.Why):
			diffs = append(diffs, fmt.Sprintf("masked copy's %s attribute = %+v, want %+v", want.Address, g, w))
		}
	}
	for name := range byName {
		diffs = append(diffs, fmt.Sprintf("masked copy's %s adds attribute %s", want.Address, name))
	}
	return diffs
}

// hiddenChange reports whether the change at path, or its attribute where
// attr names one, has sides that differ in the raw plan but read alike in
// its masked copy.
func hiddenChange(plans [2]any, path []any, attr ...any) bool {
	var sides [2][2]any
	for i, p := range plans {
		for j, side := range []string{"before", "after"} {
			sides[i][j] = walkPath(walkPath(p, append(slices.Clone(path), side)), attr)
		}
	}
	return !reflect.DeepEqual(sides[0][0], sides[0][1]) && reflect.DeepEqual(sides[1][0], sides[1][1])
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

// resourceChangeIndex is where c stands in the plan's resource changes.
func resourceChangeIndex(plan any, c seam.Change) int {
	changes, _ := walkPath(plan, []any{"resource_changes"}).([]any)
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

func decodeAny(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return v
}

// leaves are every string and number the JSON v holds at any depth, and
// every member's name.
func leaves(tb testing.TB, v jsontext.Value) []string {
	tb.Helper()
	if len(v) == 0 {
		return nil
	}
	var tree any
	if err := json.Unmarshal(v, &tree); err != nil {
		tb.Fatalf("unmarshal %s: %v", v, err)
	}
	return leavesOf(tree)
}

// leavesOf are every string and number the decoded JSON v holds at any
// depth, and every member's name.
func leavesOf(v any) []string {
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case string:
			out = append(out, x)
		case float64:
			out = append(out, fmt.Sprint(x))
		case map[string]any:
			for name, sub := range x {
				out = append(out, name)
				walk(sub)
			}
		case []any:
			for _, sub := range x {
				walk(sub)
			}
		}
	}
	walk(v)
	return out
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

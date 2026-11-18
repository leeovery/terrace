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
// but read alike masked, and so is the drift of a resource with such an
// attribute. An attribute that forces a replacement is never left out.
func factsDiffer(t *testing.T, raw []byte, u, again plan.Unit) string {
	t.Helper()
	var diffs []string
	if g, w := changeLines(again.Changes), changeLines(u.Changes); !slices.Equal(g, w) {
		return fmt.Sprintf("masked copy's changes = %q, want %q", g, w)
	}
	plans := [2]any{decodeAny(t, raw), decodeAny(t, u.Masked)}
	excused := map[string]bool{}
	for i, c := range u.Changes {
		at := []any{"resource_changes", resourceChangeIndex(plans[0], c), "change"}
		d, hidden := attributesDiffer(plans, at, c, again.Changes[i])
		diffs = append(diffs, d...)
		if hidden {
			excused[c.Address] = true
		}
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
	if g, w := flagLines(withoutDrift(again.Flags, excused)), flagLines(withoutDrift(u.Flags, excused)); !slices.Equal(g, w) {
		diffs = append(diffs, fmt.Sprintf("masked copy's flags = %q, want %q", g, w))
	}
	if again.Totals() != u.Totals() || again.Deletes() != u.Deletes() {
		diffs = append(diffs, fmt.Sprintf("masked copy's totals = %+v, deletes %v, want %+v, %v",
			again.Totals(), again.Deletes(), u.Totals(), u.Deletes()))
	}
	return strings.Join(diffs, "\n")
}

// attributesDiffer says how got's attributes differ from want's, and
// whether got leaves out one that's hidden both sides and changes.
func attributesDiffer(plans [2]any, at []any, want, got seam.Change) ([]string, bool) {
	var diffs []string
	hidden := false
	byName := map[string]seam.Attribute{}
	for _, a := range got.Attributes {
		byName[a.Name] = a
	}
	for _, w := range want.Attributes {
		g, ok := byName[w.Name]
		delete(byName, w.Name)
		switch {
		case !ok && w.Why != seam.AttributeWhyForcesReplacement && hiddenChange(plans, at, w.Name):
			hidden = true
		case !ok:
			diffs = append(diffs, fmt.Sprintf("masked copy's %s leaves out attribute %s", want.Address, w.Name))
		case g.Sensitive != w.Sensitive || g.KnownAfterApply != w.KnownAfterApply || g.Why != w.Why:
			diffs = append(diffs, fmt.Sprintf("masked copy's %s attribute = %+v, want %+v", want.Address, g, w))
		}
	}
	for name := range byName {
		diffs = append(diffs, fmt.Sprintf("masked copy's %s adds attribute %s", want.Address, name))
	}
	return diffs, hidden
}

// withoutDrift are flags less the drift of the resources excused names.
func withoutDrift(flags []seam.Flag, excused map[string]bool) []seam.Flag {
	return slices.DeleteFunc(slices.Clone(flags), func(f seam.Flag) bool {
		return f.Kind == seam.FlagKindDrift && excused[f.Address]
	})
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

// The rule the masked copy follows, modelled on decoded JSON: a part is
// hidden where its own marks are true, or don't fit it, or where the other
// side of its change marks it true, as an attribute or an object's member;
// never followed into an array.

// asMarks is mk as marks read: anything but a boolean, an object or an
// array marks what it stands at whole.
func asMarks(mk any) any {
	switch mk := mk.(type) {
	case nil, bool:
		return mk
	case map[string]any:
		out := map[string]any{}
		for name, sub := range mk {
			out[name] = asMarks(sub)
		}
		return out
	case []any:
		out := make([]any, len(mk))
		for i, sub := range mk {
			out[i] = asMarks(sub)
		}
		return out
	}
	return true
}

// marksSomething reports whether marks, as asMarks reads them, mark
// anything.
func marksSomething(mk any) bool {
	switch mk := asMarks(mk).(type) {
	case bool:
		return mk
	case map[string]any:
		for _, sub := range mk {
			if marksSomething(sub) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(mk, marksSomething)
	}
	return false
}

// marksFit reports whether own can be followed into v: it marks nothing,
// or marks an object's members or each of an array's elements.
func marksFit(v, own any) bool {
	if !marksSomething(own) {
		return true
	}
	switch own := own.(type) {
	case map[string]any:
		_, ok := v.(map[string]any)
		return ok
	case []any:
		arr, ok := v.([]any)
		return ok && len(arr) == len(own)
	}
	return false
}

// hides reports whether own and other hide v whole.
func hides(v, own, other any) bool {
	return v != nil && (!marksFit(v, own) || asMarks(other) == true)
}

// modelMask is v as the masked copy holds it: each part own and other hide
// written as placeholder gives it.
func modelMask(v, own, other any, placeholder func(any) any) any {
	own, other = asMarks(own), asMarks(other)
	if hides(v, own, other) {
		return placeholder(v)
	}
	ownObj, _ := own.(map[string]any)
	otherObj, _ := other.(map[string]any)
	ownArr, _ := own.([]any)
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for name, sub := range v {
			out[name] = modelMask(sub, ownObj[name], otherObj[name], placeholder)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, sub := range v {
			out[i] = modelMask(sub, elementOf(ownArr, i), nil, placeholder)
		}
		return out
	}
	return v
}

func elementOf(arr []any, i int) any {
	if i < len(arr) {
		return arr[i]
	}
	return nil
}

func maskedPlaceholder(any) any { return plan.Masked }

func unknownPlaceholder(v any) any { return marksSomething(v) }

// modelMarks are own as the masked copy holds them beside v: true where own
// hides a part, and marks of their kind that mark nothing where only other
// does.
func modelMarks(v, own, other any) any {
	own, other = asMarks(own), asMarks(other)
	switch {
	case v == nil:
		return own
	case !marksFit(v, own):
		return true
	case other == true:
		switch own.(type) {
		case map[string]any:
			return map[string]any{}
		case []any:
			return []any{}
		}
		return own
	}
	switch own := own.(type) {
	case map[string]any:
		obj, _ := v.(map[string]any)
		otherObj, _ := other.(map[string]any)
		out := map[string]any{}
		for name, sub := range own {
			out[name] = sub
			if value, ok := obj[name]; ok {
				out[name] = modelMarks(value, sub, otherObj[name])
			}
		}
		return out
	case []any:
		arr, _ := v.([]any)
		out := make([]any, len(own))
		for i, sub := range own {
			out[i] = modelMarks(elementOf(arr, i), sub, nil)
		}
		return out
	}
	return own
}

// modelLeaves are the leaves and names of v own and other hide, and those
// they leave shown.
func modelLeaves(v, own, other any) (hidden, shown []string) {
	own, other = asMarks(own), asMarks(other)
	if hides(v, own, other) {
		return leavesOf(v), nil
	}
	ownObj, _ := own.(map[string]any)
	otherObj, _ := other.(map[string]any)
	ownArr, _ := own.([]any)
	switch v := v.(type) {
	case map[string]any:
		for name, sub := range v {
			h, s := modelLeaves(sub, ownObj[name], otherObj[name])
			hidden, shown = append(hidden, h...), append(append(shown, name), s...)
		}
		return hidden, shown
	case []any:
		for i, sub := range v {
			h, s := modelLeaves(sub, elementOf(ownArr, i), nil)
			hidden, shown = append(hidden, h...), append(shown, s...)
		}
		return hidden, shown
	}
	return nil, leavesOf(v)
}

// position is a value in a decoded plan: where it stands, its own marks and
// the other side's, and where its marks and its unknown marks stand, where
// it has them.
type position struct {
	value, marks, unknown []any
	own, other            any
}

// positions are every value a decoded plan holds with marks beside it.
func positions(p any) []position {
	var out []position
	change := func(at []any) {
		c := walkPath(p, at)
		before, after := walkPath(c, []any{"before_sensitive"}), walkPath(c, []any{"after_sensitive"})
		out = append(out,
			position{value: path(at, "before"), marks: path(at, "before_sensitive"), own: before, other: after},
			position{value: path(at, "after"), marks: path(at, "after_sensitive"), unknown: path(at, "after_unknown"),
				own: after, other: before})
	}
	for _, list := range []string{"resource_changes", "resource_drift"} {
		changes, _ := walkPath(p, []any{list}).([]any)
		for i := range changes {
			change([]any{list, i, "change"})
		}
	}
	outputs, _ := walkPath(p, []any{"output_changes"}).(map[string]any)
	for name := range outputs {
		change([]any{"output_changes", name})
	}
	for _, vals := range [][]any{{"planned_values"}, {"prior_state", "values"}} {
		out = append(out, modulePositions(p, path(vals, "root_module"))...)
		outputs, _ := walkPath(p, path(vals, "outputs")).(map[string]any)
		for name := range outputs {
			at := path(vals, "outputs", name)
			out = append(out, position{value: path(at, "value"), own: walkPath(p, path(at, "sensitive"))})
		}
	}
	return out
}

func modulePositions(p any, at []any) []position {
	var out []position
	resources, _ := walkPath(p, path(at, "resources")).([]any)
	for i := range resources {
		r := path(at, "resources", i)
		out = append(out, position{value: path(r, "values"), marks: path(r, "sensitive_values"),
			own: walkPath(p, path(r, "sensitive_values"))})
	}
	children, _ := walkPath(p, path(at, "child_modules")).([]any)
	for i := range children {
		out = append(out, modulePositions(p, path(at, "child_modules", i))...)
	}
	return out
}

func path(at []any, steps ...any) []any { return append(slices.Clone(at), steps...) }

// assertMasksExactly fails where u's masked copy of the plan raw holds
// other than the rule gives at any value, its marks, or its unknown marks:
// a value the marks hide that shows, or one they don't that's hidden.
func assertMasksExactly(t *testing.T, raw []byte, u plan.Unit) {
	t.Helper()
	p, masked := decodeAny(t, raw), decodeAny(t, u.Masked)
	check := func(at []any, want any) {
		if got := walkPath(masked, at); !reflect.DeepEqual(roundTrip(t, got), roundTrip(t, want)) {
			t.Errorf("masked %v = %v, want %v", at, got, want)
		}
	}
	for _, pos := range positions(p) {
		v := walkPath(p, pos.value)
		check(pos.value, modelMask(v, pos.own, pos.other, maskedPlaceholder))
		if pos.marks != nil && walkPath(p, pos.marks) != nil {
			check(pos.marks, modelMarks(v, pos.own, pos.other))
		}
		if pos.unknown != nil && walkPath(p, pos.unknown) != nil {
			check(pos.unknown, modelMask(walkPath(p, pos.unknown), pos.own, pos.other, unknownPlaceholder))
		}
	}
}

// roundTrip is v as JSON reads it back, so a value and its model compare
// alike.
func roundTrip(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return decodeAny(t, data)
}

// assertHoldsNoHiddenValue fails where a leaf or name the marks hide, and
// that no value shows unmarked, survives in an attribute u gives of the
// plan raw.
func assertHoldsNoHiddenValue(t *testing.T, raw []byte, u plan.Unit) {
	t.Helper()
	p := decodeAny(t, raw)
	var hidden, shown []string
	for _, pos := range positions(p) {
		h, s := modelLeaves(walkPath(p, pos.value), pos.own, pos.other)
		hidden, shown = append(hidden, h...), append(shown, s...)
	}
	var given []string
	for _, c := range u.Changes {
		for _, a := range c.Attributes {
			given = append(append(append(given, a.Name), leaves(t, a.Before)...), leaves(t, a.After)...)
		}
	}
	for _, s := range hidden {
		if !slices.Contains(shown, s) && slices.Contains(given, s) {
			t.Errorf("%q, which the marks hide, survives in an attribute", s)
		}
	}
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

package plan_test

import (
	"encoding/json/v2"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
)

// The rule the masked copy follows, modelled on decoded JSON apart from the
// code that follows it:
//
//   - A side's marks are decided once against its own value: a part whose
//     marks don't fit it is marked true, and a resource marked true whole
//     has each attribute marked true.
//   - A part is hidden where its own marks, or another copy's, mark it true:
//     the other side of its change; for the prior state and a drift, the
//     change's after; for the planned values, its before. Another copy's
//     marks hide by attribute and object member, never into an array.
//   - A path into a resource is masked past a part any copy of it hides.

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

// marksSomething reports whether the marks mk, as read, mark anything.
func marksSomething(mk any) bool {
	switch mk := mk.(type) {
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

// effectiveMarks are mk, as read, decided against v.
func effectiveMarks(v, mk any) any {
	if v == nil || !marksSomething(mk) {
		return mk
	}
	switch mk := mk.(type) {
	case map[string]any:
		obj, ok := v.(map[string]any)
		if !ok {
			return true
		}
		out := map[string]any{}
		for name, sub := range mk {
			out[name] = effectiveMarks(obj[name], sub)
		}
		return out
	case []any:
		arr, ok := v.([]any)
		if !ok || len(arr) != len(mk) {
			return true
		}
		out := make([]any, len(mk))
		for i, sub := range mk {
			out[i] = effectiveMarks(arr[i], sub)
		}
		return out
	}
	return mk
}

// resourceMarks are a resource's effective marks: marked true whole, each
// of its attributes is.
func resourceMarks(v, mk any) any {
	eff := effectiveMarks(v, asMarks(mk))
	obj, ok := v.(map[string]any)
	if eff != true || !ok {
		return eff
	}
	out := map[string]any{}
	for name := range obj {
		out[name] = true
	}
	return out
}

func outputMarks(v, mk any) any { return effectiveMarks(v, asMarks(mk)) }

func hiddenBy(own, other any) bool { return own == true || other == true }

// eitherMarks hide what a or b mark true, by attribute and object member.
func eitherMarks(a, b any) any {
	if hiddenBy(a, b) {
		return true
	}
	ao, aok := a.(map[string]any)
	bo, bok := b.(map[string]any)
	if !aok || !bok {
		if aok {
			return a
		}
		return b
	}
	out := maps.Clone(ao)
	for name, sub := range bo {
		out[name] = eitherMarks(ao[name], sub)
	}
	return out
}

func childOf(mk any, name string) any {
	obj, _ := mk.(map[string]any)
	return obj[name]
}

func elementOf(mk any, i int) any {
	arr, _ := mk.([]any)
	if i < len(arr) {
		return arr[i]
	}
	return nil
}

// modelMask is v as the masked copy holds it: each part own and other hide
// written as placeholder gives it.
func modelMask(v, own, other any, placeholder func(any) any) any {
	if v == nil {
		return nil
	}
	if hiddenBy(own, other) {
		return placeholder(v)
	}
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for name, sub := range v {
			out[name] = modelMask(sub, childOf(own, name), childOf(other, name), placeholder)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, sub := range v {
			out[i] = modelMask(sub, elementOf(own, i), nil, placeholder)
		}
		return out
	}
	return v
}

func maskedPlaceholder(any) any { return plan.Masked }

func unknownPlaceholder(v any) any { return marksSomething(asMarks(v)) }

// modelMarks are own as the masked copy holds them beside v: where only
// other hides a part, marks of their kind that mark nothing.
func modelMarks(v, own, other any) any {
	switch {
	case v == nil || own == true:
		return own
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
		obj, ok := v.(map[string]any)
		if !ok {
			return own
		}
		out := map[string]any{}
		for name, sub := range own {
			out[name] = sub
			if value, ok := obj[name]; ok {
				out[name] = modelMarks(value, sub, childOf(other, name))
			}
		}
		return out
	case []any:
		arr, ok := v.([]any)
		if !ok {
			return own
		}
		out := make([]any, len(own))
		for i, sub := range own {
			out[i] = modelMarks(elementOf(arr, i), sub, nil)
		}
		return out
	}
	return own
}

// modelFill is a masked after with each part unknown marks reads as
// known after apply, or as Masked where own and other hide it.
func modelFill(v, unknown, own, other any) any {
	switch {
	case v == nil && hiddenBy(own, other) && marksSomething(unknown):
		return plan.Masked
	case v == nil && unknown == true:
		return plan.KnownAfterApply
	case hiddenBy(own, other) || unknown == true || !marksSomething(unknown):
		return v
	}
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for name, sub := range v {
			out[name] = modelFill(sub, childOf(unknown, name), childOf(own, name), childOf(other, name))
		}
		obj, _ := unknown.(map[string]any)
		for name, sub := range obj {
			if _, ok := v[name]; !ok && marksSomething(sub) {
				out[name] = modelAbsent(sub, childOf(own, name), childOf(other, name))
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, sub := range v {
			out[i] = modelFill(sub, elementOf(unknown, i), elementOf(own, i), nil)
		}
		return out
	}
	return v
}

func modelAbsent(unknown, own, other any) any {
	if hiddenBy(own, other) {
		return plan.Masked
	}
	obj, ok := unknown.(map[string]any)
	if !ok {
		return plan.KnownAfterApply
	}
	out := map[string]any{}
	for name, sub := range obj {
		if marksSomething(sub) {
			out[name] = modelAbsent(sub, childOf(own, name), childOf(other, name))
		}
	}
	return out
}

// modelHidePast is path with each step past a part any of copies hides
// written Masked.
func modelHidePast(path []any, copies []any) []any {
	out := slices.Clone(path)
	at := copies
	for i, step := range path {
		next := make([]any, len(at))
		for j, mk := range at {
			if mk == true {
				for k := i; k < len(out); k++ {
					out[k] = plan.Masked
				}
				return out
			}
			switch step := step.(type) {
			case string:
				next[j] = childOf(mk, step)
			case float64:
				next[j] = elementOf(mk, int(step))
			}
		}
		at = next
	}
	return out
}

// valueCopy is a value in a decoded plan: where it, its marks and its
// unknown marks stand, the effective marks it's masked along, and the
// resource it's a copy of.
type valueCopy struct {
	value, marks, unknown []any
	own, other            any
	address               string
}

type objectID struct{ address, deposed string }

// valueCopies are every value a decoded plan holds with marks beside it.
func valueCopies(p any) []valueCopy {
	var out []valueCopy
	str := func(v any) string { s, _ := v.(string); return s }
	sidesAt := func(at []any, marksOf func(v, mk any) any) [2]any {
		c := walkPath(p, at)
		return [2]any{
			marksOf(walkPath(c, []any{"before"}), walkPath(c, []any{"before_sensitive"})),
			marksOf(walkPath(c, []any{"after"}), walkPath(c, []any{"after_sensitive"})),
		}
	}
	change := func(at []any, address string, mk [2]any, also any) {
		out = append(out,
			valueCopy{value: path(at, "before"), marks: path(at, "before_sensitive"), address: address,
				own: mk[0], other: eitherMarks(mk[1], also)},
			valueCopy{value: path(at, "after"), marks: path(at, "after_sensitive"), unknown: path(at, "after_unknown"),
				address: address, own: mk[1], other: eitherMarks(mk[0], also)})
	}
	changes := map[objectID][2]any{}
	rcs, _ := walkPath(p, []any{"resource_changes"}).([]any)
	for i, rc := range rcs {
		at := []any{"resource_changes", i, "change"}
		id := objectID{str(walkPath(rc, []any{"address"})), str(walkPath(rc, []any{"deposed"}))}
		changes[id] = sidesAt(at, resourceMarks)
		change(at, id.address, changes[id], nil)
	}
	drift, _ := walkPath(p, []any{"resource_drift"}).([]any)
	for i, rc := range drift {
		at := []any{"resource_drift", i, "change"}
		id := objectID{str(walkPath(rc, []any{"address"})), str(walkPath(rc, []any{"deposed"}))}
		change(at, id.address, sidesAt(at, resourceMarks), changes[id][1])
	}
	outputs := map[string][2]any{}
	ocs, _ := walkPath(p, []any{"output_changes"}).(map[string]any)
	for name := range ocs {
		at := []any{"output_changes", name}
		outputs[name] = sidesAt(at, outputMarks)
		change(at, "", outputs[name], nil)
	}
	for _, vals := range []struct {
		at    []any
		pairs int
	}{{[]any{"planned_values"}, 0}, {[]any{"prior_state", "values"}, 1}} {
		out = append(out, moduleCopies(p, path(vals.at, "root_module"), vals.pairs, changes)...)
		outs, _ := walkPath(p, path(vals.at, "outputs")).(map[string]any)
		for name := range outs {
			at := path(vals.at, "outputs", name)
			out = append(out, valueCopy{value: path(at, "value"),
				own: walkPath(p, path(at, "sensitive")), other: outputs[name][vals.pairs]})
		}
	}
	return out
}

func moduleCopies(p any, at []any, pairs int, changes map[objectID][2]any) []valueCopy {
	var out []valueCopy
	resources, _ := walkPath(p, path(at, "resources")).([]any)
	for i, r := range resources {
		rat := path(at, "resources", i)
		address, _ := walkPath(r, []any{"address"}).(string)
		deposed, _ := walkPath(r, []any{"deposed_key"}).(string)
		out = append(out, valueCopy{value: path(rat, "values"), marks: path(rat, "sensitive_values"), address: address,
			own:   resourceMarks(walkPath(r, []any{"values"}), walkPath(r, []any{"sensitive_values"})),
			other: changes[objectID{address, deposed}][pairs]})
	}
	children, _ := walkPath(p, path(at, "child_modules")).([]any)
	for i := range children {
		out = append(out, moduleCopies(p, path(at, "child_modules", i), pairs, changes)...)
	}
	return out
}

func path(at []any, steps ...any) []any { return append(slices.Clone(at), steps...) }

// assertMasksExactly fails where u's masked copy of the plan raw holds
// other than the rule gives: at any value, its marks, its unknown marks, or
// a path into a resource. That's a value the marks hide that shows, and one
// they don't that's hidden, alike.
func assertMasksExactly(t *testing.T, raw []byte, u plan.Unit) {
	t.Helper()
	p, masked := decodeAny(t, raw), decodeAny(t, u.Masked)
	check := func(at []any, want any) {
		t.Helper()
		if got := walkPath(masked, at); !reflect.DeepEqual(roundTrip(t, got), roundTrip(t, want)) {
			t.Errorf("masked %v = %v, want %v", at, got, want)
		}
	}
	byAddress := map[string][]any{}
	for _, c := range valueCopies(p) {
		v := walkPath(p, c.value)
		check(c.value, modelMask(v, c.own, c.other, maskedPlaceholder))
		if c.marks != nil && walkPath(p, c.marks) != nil {
			check(c.marks, modelMarks(v, c.own, c.other))
		}
		if c.unknown != nil && walkPath(p, c.unknown) != nil {
			check(c.unknown, modelMask(walkPath(p, c.unknown), c.own, c.other, unknownPlaceholder))
		}
		if c.address != "" {
			byAddress[c.address] = append(byAddress[c.address], c.own)
		}
	}
	for _, list := range []string{"resource_changes", "resource_drift"} {
		rcs, _ := walkPath(p, []any{list}).([]any)
		for i, rc := range rcs {
			address, _ := walkPath(rc, []any{"address"}).(string)
			paths, _ := walkPath(rc, []any{"change", "replace_paths"}).([]any)
			for j, each := range paths {
				steps, _ := each.([]any)
				check([]any{list, i, "change", "replace_paths", j}, modelHidePast(steps, byAddress[address]))
			}
		}
	}
	attrs, _ := walkPath(p, []any{"relevant_attributes"}).([]any)
	for i, a := range attrs {
		address, _ := walkPath(a, []any{"resource"}).(string)
		steps, _ := walkPath(a, []any{"attribute"}).([]any)
		check([]any{"relevant_attributes", i, "attribute"}, modelHidePast(steps, byAddress[address]))
	}
}

// assertAttributesExact fails where an attribute u gives of the plan raw
// isn't what the masked copy says: sensitive where the marks hide it whole,
// with neither value then, and otherwise the masked copy's before, and its
// after with what's unknown filled in.
func assertAttributesExact(t *testing.T, raw []byte, u plan.Unit) {
	t.Helper()
	p, masked := decodeAny(t, raw), decodeAny(t, u.Masked)
	for _, c := range u.Changes {
		at := []any{"resource_changes", resourceChangeIndex(p, "resource_changes", c), "change"}
		mk := [2]any{
			resourceMarks(walkPath(p, path(at, "before")), walkPath(p, path(at, "before_sensitive"))),
			resourceMarks(walkPath(p, path(at, "after")), walkPath(p, path(at, "after_sensitive"))),
		}
		before := walkPath(masked, path(at, "before"))
		after := modelFill(walkPath(masked, path(at, "after")), asMarks(walkPath(p, path(at, "after_unknown"))), mk[1], mk[0])
		for _, a := range c.Attributes {
			assertAttribute(t, c, a, attributeFacts{
				sensitive: hiddenBy(childOf(mk[0], a.Name), childOf(mk[1], a.Name)),
				before:    childOf(before, a.Name), after: childOf(after, a.Name),
			})
		}
	}
}

// attributeFacts are what the masked copy says of an attribute.
type attributeFacts struct {
	sensitive     bool
	before, after any
}

func assertAttribute(t *testing.T, c seam.Change, a seam.Attribute, want attributeFacts) {
	t.Helper()
	if a.Sensitive != want.sensitive {
		t.Errorf("%s %s Sensitive = %v, want %v", c.Address, a.Name, a.Sensitive, want.sensitive)
	}
	if a.Sensitive {
		if a.Before != nil || a.After != nil {
			t.Errorf("%s %s, sensitive, = %s → %s, want neither value", c.Address, a.Name, a.Before, a.After)
		}
		return
	}
	if got := decodedOrNil(t, a.Before); !reflect.DeepEqual(got, roundTrip(t, want.before)) {
		t.Errorf("%s %s Before = %s, want %v", c.Address, a.Name, a.Before, want.before)
	}
	if a.KnownAfterApply {
		return
	}
	if got := decodedOrNil(t, a.After); !reflect.DeepEqual(got, roundTrip(t, want.after)) {
		t.Errorf("%s %s After = %s, want %v", c.Address, a.Name, a.After, want.after)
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

func decodedOrNil(t *testing.T, v []byte) any {
	t.Helper()
	if len(v) == 0 {
		return nil
	}
	return decodeAny(t, v)
}

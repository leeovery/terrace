package plan_test

import (
	"encoding/json/v2"
	"maps"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
)

// The rule the masked copy follows, written again on decoded JSON. It ports
// the code's choices, so it checks the code walks, pairs and fills as they
// say, everywhere at once, not that they're right: the integration test's
// oracle, against OpenTofu's text, is the independent check.
//
//   - A side's marks are decided once against its own value: a part whose
//     marks don't fit it, or a null or absent part they mark anything in, is
//     marked true; marks that mark nothing keep no part the value lacks,
//     known or unknown; and a resource marked true whole has each attribute
//     marked true, those known only after apply too.
//   - A resource's planned values are its change's after, its prior state
//     its before: each side's marks are its own and its copy's, into arrays
//     too, as the same value, and the copy is marked as its side. An
//     output's planned copy is its after and its prior copy either side: a
//     sensitive copy marks its side true, which hides the other too, and
//     each copy is marked along both sides' marks, each where it fits.
//   - A part is hidden where its marks, or another copy's, mark it true: the
//     other side of its change, for a resource's planned values and prior
//     state too, and the change's after for a drift. Another copy's marks
//     hide by attribute and object member, never into an array.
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

// effectiveMarks are mk, as read, decided against v, whose unknown marks
// are unknown.
func effectiveMarks(v, unknown, mk any) any {
	if !marksSomething(mk) {
		return keepParts(v, unknown, mk)
	}
	switch mk := mk.(type) {
	case map[string]any:
		obj, ok := v.(map[string]any)
		if !ok {
			return true
		}
		out := map[string]any{}
		for name, sub := range mk {
			_, has := obj[name]
			if has || marksSomething(sub) || hasMember(unknown, name) {
				out[name] = effectiveMarks(obj[name], childOf(unknown, name), sub)
			}
		}
		return out
	case []any:
		arr, ok := v.([]any)
		if !ok || len(arr) != len(mk) {
			return true
		}
		out := make([]any, len(mk))
		for i, sub := range mk {
			out[i] = effectiveMarks(arr[i], elementOf(unknown, i), sub)
		}
		return out
	}
	return mk
}

// hasMember reports whether the object v holds a member name, null or not.
func hasMember(v any, name string) bool {
	obj, _ := v.(map[string]any)
	_, ok := obj[name]
	return ok
}

// keepParts are marks that mark nothing less every part v lacks, known or
// unknown.
func keepParts(v, unknown, mk any) any {
	switch mk := mk.(type) {
	case map[string]any:
		obj, _ := v.(map[string]any)
		out := map[string]any{}
		for name, sub := range mk {
			part, has := obj[name]
			if has || hasMember(unknown, name) {
				out[name] = keepParts(part, childOf(unknown, name), sub)
			}
		}
		return out
	case []any:
		arr, _ := v.([]any)
		out := []any{}
		for i := 0; i < len(mk) && i < len(arr); i++ {
			out = append(out, keepParts(arr[i], elementOf(unknown, i), mk[i]))
		}
		return out
	}
	return mk
}

// fitsValue reports whether effective marks mk mark only parts v has, in
// v's shape.
func fitsValue(v, mk any) bool {
	return reflect.DeepEqual(roundTripMarks(effectiveMarks(v, nil, mk)), roundTripMarks(mk)) || !marksSomething(mk)
}

// roundTripMarks is mk with every part that marks nothing dropped, so marks
// compare by what they mark.
func roundTripMarks(mk any) any {
	switch mk := mk.(type) {
	case map[string]any:
		out := map[string]any{}
		for name, sub := range mk {
			if marksSomething(sub) {
				out[name] = roundTripMarks(sub)
			}
		}
		return out
	case []any:
		out := make([]any, len(mk))
		for i, sub := range mk {
			out[i] = roundTripMarks(sub)
		}
		return out
	}
	return marksSomething(mk)
}

// fittingMarks are the marks of those of a change's sides that fit v, both
// where neither does or both do.
func fittingMarks(v any, mk [2]any) any {
	before, after := fitsValue(v, mk[0]), fitsValue(v, mk[1])
	switch {
	case before && !after:
		return mk[0]
	case after && !before:
		return mk[1]
	}
	return unionMarks(mk[0], mk[1])
}

// resourceMarks are a resource's effective marks, its unknown marks
// unknown: marked true whole, each of its attributes is, those known only
// after apply too.
func resourceMarks(v, mk, unknown any) any {
	eff := effectiveMarks(v, unknown, asMarks(mk))
	obj, ok := v.(map[string]any)
	if eff != true || !ok {
		return eff
	}
	out := map[string]any{}
	for name := range obj {
		out[name] = true
	}
	unknownObj, _ := unknown.(map[string]any)
	for name := range unknownObj {
		out[name] = true
	}
	return out
}

func outputMarks(v, mk, unknown any) any { return effectiveMarks(v, unknown, asMarks(mk)) }

// unionMarks hide what a or b hide where both mark the same value, into
// arrays too; whole where their shapes can't both fit it.
func unionMarks(a, b any) any {
	switch {
	case hiddenBy(a, b):
		return true
	case !marksSomething(b):
		return a
	case !marksSomething(a):
		return b
	}
	if ao, ok := a.(map[string]any); ok {
		bo, ok := b.(map[string]any)
		if !ok {
			return true
		}
		out := maps.Clone(bo)
		for name, sub := range ao {
			out[name] = unionMarks(sub, bo[name])
		}
		return out
	}
	if as, ok := a.([]any); ok {
		bs, ok := b.([]any)
		if !ok || len(as) != len(bs) {
			return true
		}
		out := make([]any, len(as))
		for i := range as {
			out[i] = unionMarks(as[i], bs[i])
		}
		return out
	}
	return true
}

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

// modelHidePast is steps with each one past a part any of copies hides
// written Masked.
func modelHidePast(steps []any, copies []any) []any {
	out := slices.Clone(steps)
	at := copies
	for i, step := range steps {
		next := make([]any, len(at))
		for j, mk := range at {
			if mk == true {
				for k := i; k < len(out); k++ {
					out[k] = plan.Masked
				}
				return out
			}
			next[j] = stepMarks(mk, step)
		}
		at = next
	}
	return out
}

// stepMarks are the marks mk holds at a path's step: a member's by name, an
// element's by a whole number from 0.
func stepMarks(mk, step any) any {
	switch step := step.(type) {
	case string:
		return childOf(mk, step)
	case float64:
		if step >= 0 && step == math.Trunc(step) && step < math.MaxInt32 {
			return elementOf(mk, int(step))
		}
	}
	return nil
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

// changeAt is a change's effective marks, before and after, marksOf
// deciding each against its value.
func changeAt(c any, marksOf func(v, mk, unknown any) any) [2]any {
	return [2]any{
		marksOf(walkPath(c, []any{"before"}), walkPath(c, []any{"before_sensitive"}), nil),
		marksOf(walkPath(c, []any{"after"}), walkPath(c, []any{"after_sensitive"}), walkPath(c, []any{"after_unknown"})),
	}
}

// valueGroups are where a plan's sets of copies stand, and the side of a
// change each is: the planned values its after, the prior state its before.
var valueGroups = []struct {
	at []any
	is int
}{{[]any{"planned_values"}, 1}, {[]any{"prior_state", "values"}, 0}}

// modelPlanMarks are each change's effective marks by side, every copy's
// marks folded in: a resource's into the side it is; an output's sensitive
// copy into its after where planned, its before where prior, which hides
// its after too.
func modelPlanMarks(p any) (resources map[objectID][2]any, outputs map[string][2]any) {
	resources, outputs = map[objectID][2]any{}, map[string][2]any{}
	at := map[objectID][]any{}
	rcs, _ := walkPath(p, []any{"resource_changes"}).([]any)
	for i, rc := range rcs {
		id := idOf(rc, "deposed")
		at[id] = []any{"resource_changes", i, "change"}
		resources[id] = changeAt(walkPath(p, at[id]), resourceMarks)
	}
	ocs, _ := walkPath(p, []any{"output_changes"}).(map[string]any)
	for name, c := range ocs {
		outputs[name] = changeAt(c, outputMarks)
	}
	for _, g := range valueGroups {
		for _, rat := range moduleResources(p, extend(g.at, "root_module")) {
			r := walkPath(p, rat)
			id := idOf(r, "deposed_key")
			mk, ok := resources[id]
			if !ok {
				continue
			}
			c := walkPath(p, at[id])
			unknown := unknownOf(p, id, g.is)
			copyMarks := resourceMarks(walkPath(r, []any{"values"}), walkPath(r, []any{"sensitive_values"}), unknown)
			mk[g.is] = resourceMarks(walkPath(c, []any{[]string{"before", "after"}[g.is]}), unionMarks(mk[g.is], copyMarks), unknown)
			resources[id] = mk
		}
		outs, _ := walkPath(p, extend(g.at, "outputs")).(map[string]any)
		for name, o := range outs {
			mk, ok := outputs[name]
			if !ok || walkPath(o, []any{"sensitive"}) != true {
				continue
			}
			mk[g.is] = true
			outputs[name] = mk
		}
	}
	return resources, outputs
}

// unknownOf are the unknown marks of the side is of the change of the
// object id: its after's, none for its before.
func unknownOf(p any, id objectID, is int) any {
	if is == 0 {
		return nil
	}
	rcs, _ := walkPath(p, []any{"resource_changes"}).([]any)
	for _, rc := range rcs {
		if idOf(rc, "deposed") == id {
			return walkPath(rc, []any{"change", "after_unknown"})
		}
	}
	return nil
}

func idOf(r any, deposedField string) objectID {
	address, _ := walkPath(r, []any{"address"}).(string)
	deposed, _ := walkPath(r, []any{deposedField}).(string)
	return objectID{address, deposed}
}

// moduleResources are where each resource in the module at at, and the
// modules under it, stands.
func moduleResources(p any, at []any) [][]any {
	var out [][]any
	resources, _ := walkPath(p, extend(at, "resources")).([]any)
	for i := range resources {
		out = append(out, extend(at, "resources", i))
	}
	children, _ := walkPath(p, extend(at, "child_modules")).([]any)
	for i := range children {
		out = append(out, moduleResources(p, extend(at, "child_modules", i))...)
	}
	return out
}

// valueCopies are every value a decoded plan holds with marks beside it.
func valueCopies(p any) []valueCopy {
	var out []valueCopy
	change := func(at []any, address string, mk [2]any, also any) {
		out = append(out,
			valueCopy{value: extend(at, "before"), marks: extend(at, "before_sensitive"), address: address,
				own: mk[0], other: eitherMarks(mk[1], also)},
			valueCopy{value: extend(at, "after"), marks: extend(at, "after_sensitive"), unknown: extend(at, "after_unknown"),
				address: address, own: mk[1], other: eitherMarks(mk[0], also)})
	}
	resources, outputs := modelPlanMarks(p)
	rcs, _ := walkPath(p, []any{"resource_changes"}).([]any)
	for i, rc := range rcs {
		id := idOf(rc, "deposed")
		change([]any{"resource_changes", i, "change"}, id.address, resources[id], nil)
	}
	drift, _ := walkPath(p, []any{"resource_drift"}).([]any)
	for i, rc := range drift {
		at := []any{"resource_drift", i, "change"}
		id := idOf(rc, "deposed")
		change(at, id.address, changeAt(walkPath(p, at), resourceMarks), resources[id][1])
	}
	ocs, _ := walkPath(p, []any{"output_changes"}).(map[string]any)
	for name := range ocs {
		change([]any{"output_changes", name}, "", outputs[name], nil)
	}
	for _, g := range valueGroups {
		for _, rat := range moduleResources(p, extend(g.at, "root_module")) {
			r := walkPath(p, rat)
			id := idOf(r, "deposed_key")
			mk := resources[id]
			v, unknown := walkPath(r, []any{"values"}), unknownOf(p, id, g.is)
			out = append(out, valueCopy{value: extend(rat, "values"), marks: extend(rat, "sensitive_values"), address: id.address,
				own:   resourceMarks(v, unionMarks(resourceMarks(v, walkPath(r, []any{"sensitive_values"}), unknown), mk[g.is]), unknown),
				other: mk[1-g.is]})
		}
		outs, _ := walkPath(p, extend(g.at, "outputs")).(map[string]any)
		for name := range outs {
			at := extend(g.at, "outputs", name)
			v := walkPath(p, extend(at, "value"))
			out = append(out, valueCopy{value: extend(at, "value"),
				own: effectiveMarks(v, nil, unionMarks(asMarks(walkPath(p, extend(at, "sensitive"))), fittingMarks(v, outputs[name])))})
		}
	}
	return out
}

// extend is the path at, then steps.
func extend(at []any, steps ...any) []any { return append(slices.Clone(at), steps...) }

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
// with neither value then; known only after apply where its unknown marks
// say so whole, or, sensitive, in any part; and otherwise the masked copy's
// before, and its after with what's unknown filled in.
func assertAttributesExact(t *testing.T, raw []byte, u plan.Unit) {
	t.Helper()
	p, masked := decodeAny(t, raw), decodeAny(t, u.Masked)
	resources, _ := modelPlanMarks(p)
	for _, c := range u.Changes {
		at := []any{"resource_changes", resourceChangeIndex(p, "resource_changes", c), "change"}
		mk := resources[objectID{c.Address, c.Deposed}]
		unknown := asMarks(walkPath(p, extend(at, "after_unknown")))
		before := walkPath(masked, extend(at, "before"))
		after := modelFill(walkPath(masked, extend(at, "after")), unknown, mk[1], mk[0])
		for _, a := range c.Attributes {
			sensitive := hiddenBy(childOf(mk[0], a.Name), childOf(mk[1], a.Name))
			attrUnknown := childOf(unknown, a.Name)
			assertAttribute(t, c, a, attributeFacts{
				sensitive:       sensitive,
				knownAfterApply: attrUnknown == true || sensitive && marksSomething(attrUnknown),
				before:          childOf(before, a.Name), after: childOf(after, a.Name),
			})
		}
	}
}

// attributeFacts are what the masked copy says of an attribute.
type attributeFacts struct {
	sensitive, knownAfterApply bool
	before, after              any
}

func assertAttribute(t *testing.T, c seam.Change, a seam.Attribute, want attributeFacts) {
	t.Helper()
	if a.Sensitive != want.sensitive || a.KnownAfterApply != want.knownAfterApply {
		t.Errorf("%s %s Sensitive, KnownAfterApply = %v, %v, want %v, %v",
			c.Address, a.Name, a.Sensitive, a.KnownAfterApply, want.sensitive, want.knownAfterApply)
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
		if a.After != nil {
			t.Errorf("%s %s, known only after apply, After = %s, want none", c.Address, a.Name, a.After)
		}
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

package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

var fileSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "data_holding"},
		{Name: "source_map"},
		{Name: "parallelism"},
	},
	Blocks: []hcl.BlockHeaderSchema{
		{Type: "default"},
		{Type: "tier", LabelNames: []string{"name"}},
		{Type: "account_guard"},
	},
}

// settings are the attributes the default block and every tier share.
var settings = []hcl.AttributeSchema{
	{Name: "apply"},
	{Name: "destroy"},
	{Name: "plan_args"},
	{Name: "output_args"},
	{Name: "plan_expiry"},
	{Name: "plan_profile"},
	{Name: "apply_profile"},
	{Name: "delete_signin"},
}

var defaultSchema = &hcl.BodySchema{Attributes: settings}

var tierSchema = &hcl.BodySchema{
	Attributes: append([]hcl.AttributeSchema{{Name: "match", Required: true}}, settings...),
}

var guardSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "file", Required: true},
		{Name: "attribute", Required: true},
	},
}

// decoder gathers every diagnostic of a file, so one reading reports them
// all.
type decoder struct {
	diags hcl.Diagnostics
}

func decode(body hcl.Body) (*Config, hcl.Diagnostics) {
	content, diags := body.Content(fileSchema)
	d := &decoder{diags: diags}
	cfg := Zero()
	var defaults, guard *hcl.Block
	var tiers []*hcl.Block
	for _, block := range content.Blocks {
		switch block.Type {
		case "default":
			defaults = d.single(block, defaults)
		case "tier":
			tiers = append(tiers, block)
		case "account_guard":
			guard = d.single(block, guard)
		}
	}
	if defaults != nil {
		cfg.Default = d.settings(defaults.Body, defaultSchema, cfg.Default, cfg.Default)
	}
	if guard != nil {
		cfg.Guard = d.guard(guard)
	}
	cfg.Tiers = d.tiers(tiers, cfg.Default)
	d.topLevel(content.Attributes, cfg)
	return cfg, d.diags
}

// single is the one block of block's type, given first, the one seen before
// it, if any; a second is an error.
func (d *decoder) single(block, first *hcl.Block) *hcl.Block {
	if first == nil {
		return block
	}
	d.errorAt(block.DefRange, "Duplicate "+block.Type+" block",
		fmt.Sprintf("A %s block is already defined at %s; there can be only one.", block.Type, first.DefRange))
	return first
}

// tiers decodes the tier blocks. A tier takes apply and destroy from the
// default block where it leaves them out.
func (d *decoder) tiers(blocks []*hcl.Block, defaults Tier) []Tier {
	var tiers []Tier
	seen := map[string]*hcl.Block{}
	for _, block := range blocks {
		name := block.Labels[0]
		switch first, dup := seen[name]; {
		case name == "":
			d.errorAt(block.LabelRanges[0], "Invalid tier name", "A tier's name can't be empty.")
		case name == DefaultTier:
			d.errorAt(block.LabelRanges[0], "Reserved tier name",
				fmt.Sprintf("%q names the tier of units that match no tier, which the default block sets.", DefaultTier))
		case dup:
			d.errorAt(block.LabelRanges[0], "Duplicate tier",
				fmt.Sprintf("A tier %q is already defined at %s.", name, first.DefRange))
		default:
			seen[name] = block
		}
		inherit := Tier{Apply: defaults.Apply, Destroy: defaults.Destroy, PlanExpiry: DefaultPlanExpiry}
		tiers = append(tiers, d.settings(block.Body, tierSchema, inherit, Tier{Name: name}))
	}
	return tiers
}

// settings decodes a tier's or the default block's body into t, taking the
// levels and expiry it leaves out from inherit.
func (d *decoder) settings(body hcl.Body, schema *hcl.BodySchema, inherit, t Tier) Tier {
	content, diags := body.Content(schema)
	d.diags = append(d.diags, diags...)
	attrs := content.Attributes
	t.Apply = d.level(attrs["apply"], inherit.Apply)
	t.Destroy = d.level(attrs["destroy"], inherit.Destroy)
	t.PlanExpiry = d.expiry(attrs["plan_expiry"], inherit.PlanExpiry)
	if attr := attrs["match"]; attr != nil {
		t.Match = d.globs(attr)
	}
	t.PlanArgs, _ = decodeValue[[]string](d, attrs["plan_args"])
	t.OutputArgs, _ = decodeValue[[]string](d, attrs["output_args"])
	t.PlanProfile = d.profile(attrs["plan_profile"])
	t.ApplyProfile = d.profile(attrs["apply_profile"])
	t.DeleteSignin = d.profile(attrs["delete_signin"])
	return t
}

func (d *decoder) level(attr *hcl.Attribute, inherit Level) Level {
	s, ok := decodeValue[string](d, attr)
	if !ok {
		return inherit
	}
	for l, name := range levelNames {
		if s == name {
			return Level(l)
		}
	}
	d.errorAt(attr.Expr.Range(), "Invalid "+attr.Name,
		fmt.Sprintf("%s must be \"allow\", \"human\" or \"never\", not %q.", attr.Name, s))
	return inherit
}

func (d *decoder) expiry(attr *hcl.Attribute, inherit time.Duration) time.Duration {
	s, ok := decodeValue[string](d, attr)
	if !ok {
		return inherit
	}
	expiry, err := time.ParseDuration(s)
	if err != nil || expiry <= 0 {
		d.errorAt(attr.Expr.Range(), "Invalid plan_expiry",
			fmt.Sprintf("plan_expiry must be a duration above zero, such as \"30m\" or \"2h\", not %q.", s))
		return inherit
	}
	return expiry
}

func (d *decoder) globs(attr *hcl.Attribute) []Glob {
	patterns, ok := decodeValue[[]string](d, attr)
	if ok && len(patterns) == 0 {
		d.errorAt(attr.Expr.Range(), "Empty match", "A tier's match must hold at least one glob.")
	}
	globs := make([]Glob, 0, len(patterns))
	for i, p := range patterns {
		g, err := ParseGlob(p)
		if err != nil {
			d.errorAt(elementRange(attr.Expr, i), "Invalid glob", fmt.Sprintf("%q: %v.", p, err))
			continue
		}
		globs = append(globs, g)
	}
	return globs
}

// accountPlaceholder in a profile's name is the name of the unit's account.
const accountPlaceholder = "{account}"

func (d *decoder) profile(attr *hcl.Attribute) string {
	s, ok := decodeValue[string](d, attr)
	if ok && strings.ContainsAny(strings.ReplaceAll(s, accountPlaceholder, ""), "{}") {
		d.errorAt(attr.Expr.Range(), "Invalid "+attr.Name,
			fmt.Sprintf("%s can hold %s and no other braces, not %q.", attr.Name, accountPlaceholder, s))
	}
	return s
}

func (d *decoder) guard(block *hcl.Block) *Guard {
	content, diags := block.Body.Content(guardSchema)
	d.diags = append(d.diags, diags...)
	fileAttr, attributeAttr := content.Attributes["file"], content.Attributes["attribute"]
	file, ok := decodeValue[string](d, fileAttr)
	if ok && !plainFileName(file) {
		d.errorAt(fileAttr.Expr.Range(), "Invalid file",
			fmt.Sprintf("file must be a file's name, looked for in each unit's folder and the folders above it, not %q.", file))
	}
	attribute, ok := decodeValue[string](d, attributeAttr)
	if ok && !attributePath(attribute) {
		d.errorAt(attributeAttr.Expr.Range(), "Invalid attribute",
			fmt.Sprintf("attribute must be a dotted path of names, such as \"locals.account_id\", not %q.", attribute))
	}
	return &Guard{File: file, Attribute: attribute}
}

func plainFileName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`)
}

func attributePath(s string) bool {
	for name := range strings.SplitSeq(s, ".") {
		if !hclsyntax.ValidIdentifier(name) {
			return false
		}
	}
	return true
}

func (d *decoder) topLevel(attrs hcl.Attributes, cfg *Config) {
	cfg.DataHolding, _ = decodeValue[[]string](d, attrs["data_holding"])
	cfg.SourceMap, _ = decodeValue[map[string]string](d, attrs["source_map"])
	parallelism, ok := decodeValue[int](d, attrs["parallelism"])
	if ok && parallelism < 1 {
		d.errorAt(attrs["parallelism"].Expr.Range(), "Invalid parallelism",
			fmt.Sprintf("parallelism must be a whole number above zero, not %d.", parallelism))
	}
	cfg.Parallelism = parallelism
}

// decodeValue is attr's value as a T, and whether there was one: false
// where attr is nil, or its value isn't a T, which is an error.
func decodeValue[T any](d *decoder, attr *hcl.Attribute) (T, bool) {
	var v T
	if attr == nil {
		return v, false
	}
	diags := gohcl.DecodeExpression(attr.Expr, nil, &v)
	d.diags = append(d.diags, diags...)
	return v, !diags.HasErrors()
}

// elementRange is the range of a list's element i, where the list is written
// out, else the whole expression's.
func elementRange(expr hcl.Expression, i int) hcl.Range {
	if tuple, ok := expr.(*hclsyntax.TupleConsExpr); ok && i < len(tuple.Exprs) {
		return tuple.Exprs[i].Range()
	}
	return expr.Range()
}

func (d *decoder) errorAt(subject hcl.Range, summary, detail string) {
	d.diags = append(d.diags, &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  summary,
		Detail:   detail,
		Subject:  &subject,
	})
}

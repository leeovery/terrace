package config

import (
	"fmt"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/hcldiag"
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

// settingsSchema is the attributes the default block and every tier share,
// with extra ahead of them.
func settingsSchema(extra ...hcl.AttributeSchema) *hcl.BodySchema {
	attrs := append(extra,
		hcl.AttributeSchema{Name: "apply"},
		hcl.AttributeSchema{Name: "destroy"},
		hcl.AttributeSchema{Name: "plan_args"},
		hcl.AttributeSchema{Name: "output_args"},
		hcl.AttributeSchema{Name: "plan_expiry"},
	)
	for _, p := range Phases() {
		attrs = append(attrs, hcl.AttributeSchema{Name: p.attribute()})
	}
	return &hcl.BodySchema{Attributes: attrs}
}

var (
	defaultSchema = settingsSchema()
	tierSchema    = settingsSchema(hcl.AttributeSchema{Name: "match", Required: true})
	guardSchema   = &hcl.BodySchema{
		Attributes: []hcl.AttributeSchema{
			{Name: "file", Required: true},
			{Name: "attribute", Required: true},
		},
	}
)

// inherited are what a block takes where it leaves them out.
type inherited struct {
	apply, destroy Level
	expiry         time.Duration
}

// decoder gathers every diagnostic of a file, so one reading reports them
// all.
type decoder struct {
	diags hcl.Diagnostics
	// accountProfiles are the profile attributes that use {account}, an
	// error where there's no account guard to name an account.
	accountProfiles []*hcl.Attribute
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
		cfg.defaultTier = d.settings(defaults.Body, defaultSchema, inherited{LevelHuman, LevelHuman, DefaultPlanExpiry})
	}
	cfg.defaultTier.Name = DefaultTier
	if guard != nil {
		cfg.guard = d.guard(guard)
	}
	cfg.tiers = d.tiers(tiers, cfg.defaultTier)
	d.topLevel(content.Attributes, cfg)
	if cfg.guard == nil {
		d.refuseAccountProfiles()
	}
	return cfg, d.diags
}

// single is the one block of block's type, given first, the one seen before
// it, if any; a second is an error.
func (d *decoder) single(block, first *hcl.Block) *hcl.Block {
	if first == nil {
		return block
	}
	d.errorAt(block.DefRange, hcldiag.Message{Summary: "Duplicate " + block.Type + " block", Detail: fmt.Sprintf("A %s block is already defined at %s; there can be only one.", block.Type, first.DefRange)})
	return first
}

// tiers decodes the tier blocks. A tier takes apply and destroy from the
// default block where it leaves them out, and nothing else.
func (d *decoder) tiers(blocks []*hcl.Block, defaults Tier) []Tier {
	var tiers []Tier
	seen := map[TierName]*hcl.Block{}
	for _, block := range blocks {
		name := TierName(block.Labels[0])
		switch first, dup := seen[name]; {
		case name == "":
			d.errorAt(block.LabelRanges[0], hcldiag.Message{Summary: "Invalid tier name", Detail: "A tier's name can't be empty."})
		case name == DefaultTier:
			d.errorAt(block.LabelRanges[0], hcldiag.Message{Summary: "Reserved tier name", Detail: fmt.Sprintf("%q names the tier of units that match no tier, which the default block sets.", DefaultTier)})
		case dup:
			d.errorAt(block.LabelRanges[0], hcldiag.Message{Summary: "Duplicate tier", Detail: fmt.Sprintf("A tier %q is already defined at %s.", name, first.DefRange)})
		default:
			seen[name] = block
		}
		t := d.settings(block.Body, tierSchema, inherited{defaults.Apply, defaults.Destroy, DefaultPlanExpiry})
		t.Name = name
		tiers = append(tiers, t)
	}
	return tiers
}

// settings decodes a tier's or the default block's body.
func (d *decoder) settings(body hcl.Body, schema *hcl.BodySchema, inherit inherited) Tier {
	content, diags := body.Content(schema)
	d.diags = append(d.diags, diags...)
	attrs := content.Attributes
	t := Tier{
		Apply:      d.level(attrs["apply"], inherit.apply),
		Destroy:    d.level(attrs["destroy"], inherit.destroy),
		PlanExpiry: d.expiry(attrs["plan_expiry"], inherit.expiry),
	}
	if attr := attrs["match"]; attr != nil {
		t.Match = d.globs(attr)
	}
	t.PlanArgs, _ = decodeValue[[]string](d, attrs["plan_args"])
	t.OutputArgs, _ = decodeValue[[]string](d, attrs["output_args"])
	for _, p := range Phases() {
		if profile := d.profile(attrs[p.attribute()]); profile != "" {
			if t.Profiles == nil {
				t.Profiles = map[Phase]ProfileTemplate{}
			}
			t.Profiles[p] = profile
		}
	}
	return t
}

func (d *decoder) level(attr *hcl.Attribute, inherit Level) Level {
	s, ok := decodeValue[string](d, attr)
	if !ok {
		return inherit
	}
	l, err := ParseLevel(s)
	if err != nil {
		d.errorAt(attr.Expr.Range(), hcldiag.Message{Summary: "Invalid " + attr.Name, Detail: fmt.Sprintf("%s must be %q, %q or %q, not %q.", attr.Name, LevelAllow, LevelHuman, LevelNever, s)})
		return inherit
	}
	return l
}

func (d *decoder) expiry(attr *hcl.Attribute, inherit time.Duration) time.Duration {
	s, ok := decodeValue[string](d, attr)
	if !ok {
		return inherit
	}
	expiry, err := time.ParseDuration(s)
	if err != nil || expiry <= 0 {
		d.errorAt(attr.Expr.Range(), hcldiag.Message{Summary: "Invalid plan_expiry", Detail: fmt.Sprintf("plan_expiry must be a duration above zero, such as \"30m\" or \"2h\", not %q.", s)})
		return inherit
	}
	return expiry
}

func (d *decoder) globs(attr *hcl.Attribute) []Glob {
	patterns, ok := decodeValue[[]string](d, attr)
	if ok && len(patterns) == 0 {
		d.errorAt(attr.Expr.Range(), hcldiag.Message{Summary: "Empty match", Detail: "A tier's match must hold at least one glob."})
	}
	globs := make([]Glob, 0, len(patterns))
	for i, p := range patterns {
		g, err := ParseGlob(p)
		if err != nil {
			d.errorAt(elementRange(attr.Expr, i), hcldiag.Message{Summary: "Invalid glob", Detail: fmt.Sprintf("%q: %v.", p, err)})
			continue
		}
		globs = append(globs, g)
	}
	return globs
}

func (d *decoder) profile(attr *hcl.Attribute) ProfileTemplate {
	s, ok := decodeValue[string](d, attr)
	if !ok {
		return ""
	}
	profile, err := ParseProfileTemplate(s)
	if err != nil {
		d.errorAt(attr.Expr.Range(), hcldiag.Message{Summary: "Invalid " + attr.Name, Detail: fmt.Sprintf("%s: %v.", attr.Name, err)})
		return ""
	}
	if profile.NeedsAccount() {
		d.accountProfiles = append(d.accountProfiles, attr)
	}
	return profile
}

// refuseAccountProfiles refuses each profile made from an account's name in
// a config with no account guard, where no unit has an account.
func (d *decoder) refuseAccountProfiles() {
	for _, attr := range d.accountProfiles {
		d.errorAt(attr.Expr.Range(), hcldiag.Message{Summary: "Profile needs an account guard", Detail: fmt.Sprintf("%s uses %s, the name of the unit's account, but with no account_guard block no unit has one.", attr.Name, accountPlaceholder)})
	}
}

func (d *decoder) guard(block *hcl.Block) *account.Guard {
	content, diags := block.Body.Content(guardSchema)
	d.diags = append(d.diags, diags...)
	fileAttr, attributeAttr := content.Attributes["file"], content.Attributes["attribute"]
	var g account.Guard
	if s, ok := decodeValue[string](d, fileAttr); ok {
		file, err := account.ParseGuardFile(s)
		if err != nil {
			d.errorAt(fileAttr.Expr.Range(), hcldiag.Message{Summary: "Invalid file", Detail: fmt.Sprintf("%v, looked for in the folders above each unit.", err)})
		}
		g.File = file
	}
	if s, ok := decodeValue[string](d, attributeAttr); ok {
		at, err := account.ParseAttributePath(s)
		if err != nil {
			d.errorAt(attributeAttr.Expr.Range(), hcldiag.Message{Summary: "Invalid attribute", Detail: fmt.Sprintf("%v, such as \"locals.account_id\".", err)})
		}
		g.Attribute = at
	}
	return &g
}

func (d *decoder) topLevel(attrs hcl.Attributes, cfg *Config) {
	cfg.dataHolding, _ = decodeValue[[]string](d, attrs["data_holding"])
	cfg.sourceMap, _ = decodeValue[map[string]string](d, attrs["source_map"])
	parallelism, ok := decodeValue[int](d, attrs["parallelism"])
	if ok && parallelism < 1 {
		d.errorAt(attrs["parallelism"].Expr.Range(), hcldiag.Message{Summary: "Invalid parallelism", Detail: fmt.Sprintf("parallelism must be a whole number above zero, not %d.", parallelism)})
	}
	cfg.parallelism = parallelism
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

func (d *decoder) errorAt(subject hcl.Range, m hcldiag.Message) {
	d.diags = append(d.diags, hcldiag.At(subject, m))
}

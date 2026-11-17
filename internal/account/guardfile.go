package account

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/leeovery/terrace/internal/hcldiag"
)

// guardSource is a guard file to read an ID from.
type guardSource struct {
	// Name is the file's name in diagnostics, its path from the root.
	Name      string
	Src       []byte
	Attribute AttributePath
}

// readID is the account ID in g at its attribute, a literal string of 12
// digits. With any error among the diagnostics, there's no ID.
func readID(parser *hclparse.Parser, g guardSource) (ID, hcl.Diagnostics) {
	f, diags := parser.ParseHCL(g.Src, g.Name)
	if diags.HasErrors() {
		return "", diags
	}
	attr, attrDiags := findAttribute(f.Body, g)
	diags = append(diags, attrDiags...)
	if attr == nil || diags.HasErrors() {
		return "", diags
	}
	value, valueDiags := attr.Expr.Value(nil)
	if valueDiags.HasErrors() || !value.IsWhollyKnown() {
		return "", append(diags, hcldiag.At(attr.Expr.Range(), hcldiag.Message{
			Summary: "Unreadable account ID",
			Detail:  fmt.Sprintf("terrace reads %s as a literal string of 12 digits, and can't evaluate this expression without its context.", g.Attribute),
		}))
	}
	if !stringLiteral(attr.Expr) || value.IsNull() || value.Type() != cty.String {
		return "", append(diags, invalidID(attr, g.Attribute))
	}
	id, err := ParseID(value.AsString())
	if err != nil {
		return "", append(diags, invalidID(attr, g.Attribute))
	}
	return id, diags
}

// stringLiteral reports whether expr is a string written out, with no
// interpolation: an expression that only evaluates to one, such as
// true ? 1.11122223333e11 : "", isn't.
func stringLiteral(expr hcl.Expression) bool {
	tmpl, ok := expr.(*hclsyntax.TemplateExpr)
	return ok && tmpl.IsStringLiteral()
}

func invalidID(attr *hcl.Attribute, at AttributePath) *hcl.Diagnostic {
	return hcldiag.At(attr.Expr.Range(), hcldiag.Message{
		Summary: "Invalid account ID",
		Detail:  fmt.Sprintf("%s must be a string of 12 digits, written out, such as \"111122223333\".", at),
	})
}

// findAttribute is the attribute at g's path in body, nil where there's
// none, or more than one.
func findAttribute(body hcl.Body, g guardSource) (*hcl.Attribute, hcl.Diagnostics) {
	blockTypes, name := g.Attribute.parts()
	bodies := []hcl.Body{body}
	var diags hcl.Diagnostics
	for _, blockType := range blockTypes {
		var blockDiags hcl.Diagnostics
		bodies, blockDiags = blocks(bodies, blockType)
		diags = append(diags, blockDiags...)
	}
	var found []*hcl.Attribute
	schema := &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}}
	for _, b := range bodies {
		content, _, contentDiags := b.PartialContent(schema)
		diags = append(diags, contentDiags...)
		for _, attr := range content.Attributes {
			found = append(found, attr)
		}
	}
	switch len(found) {
	case 0:
		return nil, append(diags, hcldiag.At(hcldiag.FileStart(g.Name), hcldiag.Message{
			Summary: "No account ID",
			Detail:  fmt.Sprintf("%s holds no %s, where the account guard reads the account ID.", g.Name, g.Attribute),
		}))
	case 1:
		return found[0], diags
	}
	return nil, append(diags, hcldiag.At(found[1].Range, hcldiag.Message{
		Summary: "Duplicate account ID",
		Detail:  fmt.Sprintf("%s is already defined at %s.", g.Attribute, found[0].Range),
	}))
}

// blocks are the bodies of every unlabelled block of blockType in bodies.
func blocks(bodies []hcl.Body, blockType string) ([]hcl.Body, hcl.Diagnostics) {
	schema := &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: blockType}}}
	var inner []hcl.Body
	var diags hcl.Diagnostics
	for _, b := range bodies {
		content, _, contentDiags := b.PartialContent(schema)
		diags = append(diags, contentDiags...)
		for _, block := range content.Blocks {
			inner = append(inner, block.Body)
		}
	}
	return inner, diags
}

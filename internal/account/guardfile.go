package account

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"

	"github.com/leeovery/terrace/internal/hcldiag"
)

var accountID = regexp.MustCompile(`^[0-9]{12}$`)

// readID is the account ID in src, the guard file named file, at attribute,
// a dotted path: the blocks it names, then the attribute in them. The value
// must be a literal string of 12 digits.
func readID(parser *hclparse.Parser, src []byte, file, attribute string) (ID, hcl.Diagnostics) {
	f, diags := parser.ParseHCL(src, file)
	if diags.HasErrors() {
		return "", diags
	}
	attr, diags := findAttribute(f.Body, file, attribute)
	if attr == nil {
		return "", diags
	}
	value, valueDiags := attr.Expr.Value(nil)
	if valueDiags.HasErrors() || !value.IsWhollyKnown() {
		return "", append(diags, hcldiag.At(attr.Expr.Range(), "Unreadable account ID",
			fmt.Sprintf("terrace reads %s as a literal string of 12 digits, and can't evaluate this expression without its context.", attribute)))
	}
	if value.IsNull() || value.Type() != cty.String || !accountID.MatchString(value.AsString()) {
		return "", append(diags, hcldiag.At(attr.Expr.Range(), "Invalid account ID",
			fmt.Sprintf("%s must be a string of 12 digits, such as \"111122223333\".", attribute)))
	}
	return ID(value.AsString()), diags
}

// findAttribute is the attribute at the dotted path in body, nil where
// there's none, or more than one.
func findAttribute(body hcl.Body, file, attribute string) (*hcl.Attribute, hcl.Diagnostics) {
	names := strings.Split(attribute, ".")
	bodies := []hcl.Body{body}
	var diags hcl.Diagnostics
	for _, blockType := range names[:len(names)-1] {
		var blockDiags hcl.Diagnostics
		bodies, blockDiags = blocks(bodies, blockType)
		diags = append(diags, blockDiags...)
	}
	var found []*hcl.Attribute
	schema := &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: names[len(names)-1]}}}
	for _, b := range bodies {
		content, _, contentDiags := b.PartialContent(schema)
		diags = append(diags, contentDiags...)
		for _, attr := range content.Attributes {
			found = append(found, attr)
		}
	}
	switch len(found) {
	case 0:
		return nil, append(diags, hcldiag.At(hcldiag.FileStart(file), "No account ID",
			fmt.Sprintf("%s holds no %s, where the account guard reads the account ID.", file, attribute)))
	case 1:
		return found[0], diags
	}
	return nil, append(diags, hcldiag.At(found[1].Range, "Duplicate account ID",
		fmt.Sprintf("%s is already defined at %s.", attribute, found[0].Range)))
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

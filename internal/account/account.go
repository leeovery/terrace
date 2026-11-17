// Package account reads the account guard's side in the tree: which account
// each unit is in, and the account ID its guard file expects.
package account

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"

	"github.com/leeovery/terrace/internal/config"
)

// Account is a folder that holds the guard's file.
type Account struct {
	// Name is the folder's name.
	Name string
	// Dir is the folder's slash path from the root.
	Dir string
	// File is the guard file's slash path from the root.
	File string
	// ID is the account ID the file expects.
	ID string
}

var accountID = regexp.MustCompile(`^[0-9]{12}$`)

// Accounts is the account of each of units, slash paths from root: the
// folder holding the nearest guard file at or above the unit, up to the
// root. A unit with no guard file above it has no account, a nil entry; so
// has every unit where g is nil, with no guard set. A guard file whose ID
// terrace can't read is a *config.Error.
func Accounts(root string, g *config.Guard, units []string) (map[string]*Account, error) {
	accounts := make(map[string]*Account, len(units))
	if g == nil {
		for _, u := range units {
			accounts[u] = nil
		}
		return accounts, nil
	}
	r := &reader{root: root, guard: g, parser: hclparse.NewParser(), byDir: map[string]*Account{}}
	for _, u := range units {
		accounts[u] = r.nearest(u)
	}
	if r.diags.HasErrors() {
		return nil, &config.Error{Diagnostics: r.diags, Files: r.parser.Files()}
	}
	return accounts, nil
}

type reader struct {
	root   string
	guard  *config.Guard
	parser *hclparse.Parser
	// byDir holds each folder looked in, nil where it holds no guard file.
	byDir map[string]*Account
	diags hcl.Diagnostics
}

func (r *reader) nearest(unit string) *Account {
	for dir := unit; ; dir = path.Dir(dir) {
		if account := r.at(dir); account != nil {
			return account
		}
		if dir == "." {
			return nil
		}
	}
}

// at is the account of dir, where it holds a guard file.
func (r *reader) at(dir string) *Account {
	if account, seen := r.byDir[dir]; seen {
		return account
	}
	var account *Account
	info, err := os.Stat(filepath.Join(r.root, filepath.FromSlash(dir), r.guard.File))
	if err == nil && !info.IsDir() {
		account = r.read(dir)
	}
	r.byDir[dir] = account
	return account
}

func (r *reader) read(dir string) *Account {
	name := path.Base(dir)
	if dir == "." {
		name = filepath.Base(r.root)
	}
	file := path.Join(dir, r.guard.File)
	account := &Account{Name: name, Dir: dir, File: file}
	src, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(file)))
	if err != nil {
		r.diags = append(r.diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Unreadable guard file",
			Detail:   fmt.Sprintf("terrace can't read %s: %v.", file, err),
		})
		return account
	}
	f, diags := r.parser.ParseHCL(src, file)
	r.diags = append(r.diags, diags...)
	if diags.HasErrors() {
		return account
	}
	account.ID = r.id(f, file)
	return account
}

// id is the account ID at the guard's attribute in f.
func (r *reader) id(f *hcl.File, file string) string {
	attr := r.attribute(f, file)
	if attr == nil {
		return ""
	}
	value, diags := attr.Expr.Value(nil)
	if diags.HasErrors() || !value.IsWhollyKnown() {
		r.errorAt(attr.Expr.Range(), "Unreadable account ID",
			fmt.Sprintf("terrace reads %s as a literal string of 12 digits, and can't evaluate this expression without its context.", r.guard.Attribute))
		return ""
	}
	if value.IsNull() || value.Type() != cty.String || !accountID.MatchString(value.AsString()) {
		r.errorAt(attr.Expr.Range(), "Invalid account ID",
			fmt.Sprintf("%s must be a string of 12 digits, such as \"111122223333\".", r.guard.Attribute))
		return ""
	}
	return value.AsString()
}

// attribute finds the guard's dotted attribute in f: the blocks its path
// names, then the attribute in them.
func (r *reader) attribute(f *hcl.File, file string) *hcl.Attribute {
	names := strings.Split(r.guard.Attribute, ".")
	bodies := []hcl.Body{f.Body}
	for _, blockType := range names[:len(names)-1] {
		bodies = r.blocks(bodies, blockType)
	}
	var found []*hcl.Attribute
	schema := &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: names[len(names)-1]}}}
	for _, body := range bodies {
		content, _, diags := body.PartialContent(schema)
		r.diags = append(r.diags, diags...)
		for _, attr := range content.Attributes {
			found = append(found, attr)
		}
	}
	switch len(found) {
	case 0:
		start := hcl.Pos{Line: 1, Column: 1}
		r.errorAt(hcl.Range{Filename: file, Start: start, End: start}, "No account ID",
			fmt.Sprintf("%s holds no %s, where the account guard reads the account ID.", file, r.guard.Attribute))
		return nil
	case 1:
		return found[0]
	default:
		r.errorAt(found[1].Range, "Duplicate account ID",
			fmt.Sprintf("%s is already defined at %s.", r.guard.Attribute, found[0].Range))
		return nil
	}
}

// blocks are the bodies of every unlabelled block of blockType in bodies.
func (r *reader) blocks(bodies []hcl.Body, blockType string) []hcl.Body {
	schema := &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: blockType}}}
	var inner []hcl.Body
	for _, body := range bodies {
		content, _, diags := body.PartialContent(schema)
		r.diags = append(r.diags, diags...)
		for _, block := range content.Blocks {
			inner = append(inner, block.Body)
		}
	}
	return inner
}

func (r *reader) errorAt(subject hcl.Range, summary, detail string) {
	r.diags = append(r.diags, &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  summary,
		Detail:   detail,
		Subject:  &subject,
	})
}

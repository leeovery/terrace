// Package account reads the account guard's side in the tree: which account
// each unit is in, and the account ID its guard file expects.
package account

import (
	"fmt"
	"os"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"

	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/regularfile"
	"github.com/leeovery/terrace/internal/unit"
)

type (
	// ID is a cloud account's ID, such as 111122223333.
	ID string
	// Name is an account's name: the name of the folder holding its guard
	// file.
	Name string
)

// Guard is the account guard's settings: each unit's expected account ID is
// read from File, the nearest one above the unit, at Attribute, a dotted
// path such as locals.account_id.
type Guard struct {
	File      string
	Attribute string
}

// Account is a folder that holds the guard's file.
type Account struct {
	Name Name
	Dir  unit.Path
	File unit.Path
	ID   ID
}

// Input is what Find reads.
type Input struct {
	// Root is the repo's root, where every guard file is read.
	Root *os.Root
	// RootName names the account of a guard file at the root itself: the
	// repo's name, which every clone and worktree shares, never the name of
	// the folder a checkout happens to sit in.
	RootName Name
	// Guard is nil where there's no account guard, and so no accounts.
	Guard *Guard
	Units []unit.Path
}

// Find is the account of each of in's units that has one: the folder holding
// the nearest guard file above the unit, starting at its parent, up to the
// root. A unit with no guard file above it has none, and no entry. A guard
// file whose ID terrace can't read is a *hcldiag.Error.
func Find(in Input) (map[unit.Path]Account, error) {
	accounts := make(map[unit.Path]Account, len(in.Units))
	if in.Guard == nil {
		return accounts, nil
	}
	r := &reader{in: in, parser: hclparse.NewParser(), byDir: map[unit.Path]*Account{}}
	for _, u := range in.Units {
		if a := r.nearest(u); a != nil {
			accounts[u] = *a
		}
	}
	if r.diags.HasErrors() {
		return nil, &hcldiag.Error{Diagnostics: r.diags, Files: r.parser.Files()}
	}
	return accounts, nil
}

type reader struct {
	in     Input
	parser *hclparse.Parser
	// byDir holds each folder looked in, nil where it holds no guard file.
	byDir map[unit.Path]*Account
	diags hcl.Diagnostics
}

func (r *reader) nearest(u unit.Path) *Account {
	for dir, ok := u.Parent(); ok; dir, ok = dir.Parent() {
		if a := r.at(dir); a != nil {
			return a
		}
	}
	return nil
}

// at is the account of dir, where it holds a guard file.
func (r *reader) at(dir unit.Path) *Account {
	if a, seen := r.byDir[dir]; seen {
		return a
	}
	a := r.read(dir)
	r.byDir[dir] = a
	return a
}

// read is the account of dir, nil where it holds no guard file. A guard file
// that's there but can't be read is a diagnostic, and still an account, so
// its units never take one further up.
func (r *reader) read(dir unit.Path) *Account {
	file, err := dir.Join(r.in.Guard.File)
	if err != nil {
		r.unreadable(r.in.Guard.File, err)
		return nil
	}
	ok, err := regularfile.Exists(r.in.Root, file.String())
	if !ok && err == nil {
		return nil
	}
	a := &Account{Name: Name(dir.Base()), Dir: dir, File: file}
	if dir.IsRoot() {
		a.Name = r.in.RootName
	}
	if err != nil {
		r.unreadable(file.String(), err)
		return a
	}
	src, err := r.in.Root.ReadFile(file.String())
	if err != nil {
		r.unreadable(file.String(), err)
		return a
	}
	id, diags := readID(r.parser, src, file.String(), r.in.Guard.Attribute)
	r.diags = append(r.diags, diags...)
	a.ID = id
	return a
}

func (r *reader) unreadable(file string, err error) {
	r.diags = append(r.diags, hcldiag.At(hcldiag.FileStart(file), "Unreadable guard file",
		fmt.Sprintf("terrace can't read %s: %v.", file, err)))
}

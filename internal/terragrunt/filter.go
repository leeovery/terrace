package terragrunt

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/unit"
)

// Flags widen or narrow a run's units, as Terragrunt's own filters would
// (spec 3.2.1, 3.2.3).
type Flags struct {
	// WithDeps takes the units the target's units depend on too.
	WithDeps bool
	// Affected takes only the target's units Terragrunt's
	// --filter-affected finds changed between the repo's default branch
	// and the current branch.
	Affected bool
}

// reachesOut reports whether the flags can take units outside the target.
func (f Flags) reachesOut() bool { return f.WithDeps }

// scope is the folder discovery's finds run in, and the root's path from
// it: the top of the root's git work tree, or the root where it's in none.
type scope struct {
	dir string
	// prefix is the root's slash path from dir, empty where they're one.
	prefix string
}

func scopeOf(r repo.Repo) scope {
	if r.GitTop == "" {
		return scope{dir: r.Root}
	}
	rel, err := filepath.Rel(r.GitTop, r.Root)
	if err != nil || rel == "." {
		return scope{dir: r.GitTop}
	}
	return scope{dir: r.GitTop, prefix: filepath.ToSlash(rel)}
}

// filters are the --filter arguments of the units under target, as f
// narrows or widens them, less those under the folders apart: the
// target's folder, and with --with-deps its dependencies (spec 3.2.1).
//
// A path filter ending in ** takes no unit at its own folder, so a target
// takes two, and --with-deps takes each with its dependencies, as
// '{./unit}...' does. Each filter names the root by its path from s's
// folder, so a root no filter can hold is refused whatever the target.
func (s scope) filters(target unit.Path, f Flags, apart []string) ([]string, error) {
	if err := s.rootFilterable(); err != nil {
		return nil, err
	}
	at := path.Join(s.prefix, target.String())
	if err := s.filterable(at); err != nil {
		return nil, err
	}
	exclusions, err := s.exclusions(at, f, apart)
	if err != nil {
		return nil, err
	}
	return append(filterArgs(targetFilters(at, f)), exclusions...), nil
}

// exclusions are the --filter arguments that leave out the units under
// the folders apart, slash paths from s's folder, within the reach of a
// run of the folder at, as f widens it: at's folder, or with --with-deps
// the whole of s's. A folder outside it is no matter, though no filter
// could name it.
func (s scope) exclusions(at string, f Flags, apart []string) ([]string, error) {
	var exprs []string
	for _, n := range apart {
		if !f.reachesOut() && at != "." && n != at && !strings.HasPrefix(n, at+"/") {
			continue
		}
		if err := s.filterable(n); err != nil {
			return nil, err
		}
		exprs = append(exprs, "!./"+n, "!./"+n+"/**")
	}
	return filterArgs(exprs), nil
}

// filterArgs are exprs, each a --filter argument.
func filterArgs(exprs []string) []string {
	args := make([]string, 0, 2*len(exprs))
	for _, e := range exprs {
		args = append(args, "--filter", e)
	}
	return args
}

// rootFilterable refuses s's root where no filter can hold its path from
// s's folder, which every filter names it by.
func (s scope) rootFilterable() error {
	if !holds(s.prefix) {
		return &UnfilterableError{Name: s.prefix, Root: true}
	}
	return nil
}

// filterable refuses p, a slash path from s's folder, where no filter can
// hold it, naming it by its path from the root, as the person gives paths
// (2.1.3).
func (s scope) filterable(p string) error {
	if holds(p) {
		return nil
	}
	return &UnfilterableError{Name: s.rooted(p)}
}

// rooted is p, a slash path from s's folder, as a path from the root.
func (s scope) rooted(p string) string {
	if s.prefix == "" {
		return p
	}
	rel, err := filepath.Rel(filepath.FromSlash(s.prefix), filepath.FromSlash(p))
	if err != nil {
		return p
	}
	return filepath.ToSlash(rel)
}

// targetFilters are the filter expressions of the units at the folder at,
// a slash path from the folder find runs in that a filter can hold, as f
// widens them: none where at is that folder and f leaves its units whole.
func targetFilters(at string, f Flags) []string {
	var exprs []string
	switch {
	case at != ".":
		exprs = []string{"./" + at, "./" + at + "/**"}
	case f.WithDeps:
		exprs = []string{".", "./**"}
	}
	if f.WithDeps {
		for i := range exprs {
			exprs[i] = "{" + exprs[i] + "}..."
		}
	}
	return exprs
}

// unitFilters are the --filter arguments that name exactly units, by
// their paths from the root, from s's folder, each with its dependencies
// where f takes them.
func (s scope) unitFilters(units []unit.Path, f Flags) ([]string, error) {
	exprs := make([]string, 0, len(units))
	for _, u := range units {
		at := path.Join(s.prefix, u.String())
		if err := s.filterable(at); err != nil {
			return nil, err
		}
		e := "./" + at
		if at == "." {
			e = "."
		}
		if f.WithDeps {
			e = "{" + e + "}..."
		}
		exprs = append(exprs, e)
	}
	return filterArgs(exprs), nil
}

// changedUnder reads the units --filter-affected finds into those at or
// below target, by their paths from the root, with none of their
// dependencies, which it names in Terragrunt's own work tree of the
// default branch.
func (s scope) changedUnder(target unit.Path) func([]found) ([]Unit, error) {
	return func(found []found) ([]Unit, error) {
		var units []Unit
		for _, f := range found {
			if p, ok := s.fromRoot(f.path); ok && p.Under(target) {
				units = append(units, Unit{Path: p})
			}
		}
		return units, nil
	}
}

// units are found's units by their paths from the root. A unit outside the
// root is refused; a dependency outside it is no unit terrace can name, so
// it's left out.
func (s scope) units(found []found) ([]Unit, error) {
	units := make([]Unit, 0, len(found))
	for _, f := range found {
		p, ok := s.fromRoot(f.path)
		if !ok {
			return nil, &OutsideError{Unit: f.path}
		}
		u := Unit{Path: p}
		for _, dep := range f.deps {
			if d, ok := s.fromRoot(dep); ok {
				u.Dependencies = append(u.Dependencies, d)
			}
		}
		units = append(units, u)
	}
	return units, nil
}

// fromRoot is the path from the root of listed, a path from s's folder,
// and false where it's outside the root.
func (s scope) fromRoot(listed string) (unit.Path, bool) {
	rel := path.Clean(listed)
	if s.prefix != "" {
		var ok bool
		if rel, ok = strings.CutPrefix(rel, s.prefix); !ok || rel != "" && rel[0] != '/' {
			return unit.Path{}, false
		}
		rel = "." + rel
	}
	p, err := unit.ParsePath(rel)
	return p, err == nil
}

// ErrUnfilterable is what an *UnfilterableError unwraps to.
var ErrUnfilterable = errors.New("a name --filter can't hold")

// UnfilterableError refuses a name no --filter can hold: a folder's path
// from the repo's root, as the person gives paths (2.1.3), or, where Root
// is set, the root's own path from the top of its git work tree, where
// Terragrunt finds units.
type UnfilterableError struct {
	Name string
	Root bool
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *UnfilterableError) Error() string { return fmt.Sprintf("%q: %v", e.Name, ErrUnfilterable) }

// Unwrap gives ErrUnfilterable.
func (e *UnfilterableError) Unwrap() error { return ErrUnfilterable }

// Kind is errkind.KindConfig.
func (e *UnfilterableError) Kind() errkind.Kind { return errkind.KindConfig }

// FilterSyntax are the characters Terragrunt's filters read as more than a
// path: globs, graph and git expressions, braces, negation, intersection
// and attributes, and the parentheses and backslash its parser takes for
// its own, proven on 1.1.6.
const FilterSyntax = "*?[]{}|!^=,()\\"

// holds reports whether a filter can hold the path p: not where it holds
// filter syntax, nor a name that begins or ends in a space or other blank,
// which a filter trims, so it names another folder.
func holds(p string) bool {
	if strings.ContainsAny(p, FilterSyntax) || strings.Contains(p, "...") {
		return false
	}
	for name := range strings.SplitSeq(p, "/") {
		if strings.TrimSpace(name) != name {
			return false
		}
	}
	return true
}

// runFilters are the --filter arguments that name exactly units, from the
// repo's root, the folder runs start in.
func runFilters(units []unit.Path) ([]string, error) {
	args := make([]string, 0, 2*len(units))
	for _, u := range units {
		if !holds(u.String()) {
			return nil, &UnfilterableError{Name: u.String()}
		}
		f := "./" + u.String()
		if u.IsRoot() {
			f = "."
		}
		args = append(args, "--filter", f)
	}
	return args, nil
}

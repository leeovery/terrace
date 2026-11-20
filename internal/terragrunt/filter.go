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
	// Affected takes only the target's units changed between the repo's
	// default branch and the current branch.
	Affected bool
}

// reachesOut reports whether the flags can take units outside the target.
func (f Flags) reachesOut() bool { return f.WithDeps }

// changedSince is the filter of the units changed between branch and the
// current branch: --filter-affected's own where branch is the repo's
// default, and a filter, which only can be intersected with the target's.
// A branch holding ] would end the expression early, so it's refused.
func changedSince(branch string) (string, error) {
	if strings.Contains(branch, "]") {
		return "", &UnfilterableError{Name: branch, Branch: true}
	}
	return "[" + branch + "...HEAD]", nil
}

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

// filters are the --filter arguments of the units under target, as flags
// narrow or widen them, and none in the nested checkouts within their
// reach: the target's folder, or with --with-deps the whole of s's.
//
// A path filter ending in ** takes no unit at its own folder, so a target
// takes two. --with-deps takes each with its dependencies, as
// '{./unit}...' does; --affected intersects each with changed, the filter
// of the units changed since the default branch, '...' taking their
// dependencies (spec 3.2.1, 3.2.3). Each filter names the root by its path
// from s's folder, so a root no filter can hold is refused whatever the
// target.
func (s scope) filters(target unit.Path, f Flags, changed string, nested []string) ([]string, error) {
	if !holds(s.prefix) {
		return nil, &UnfilterableError{Name: s.prefix, Root: true}
	}
	at := path.Join(s.prefix, target.String())
	if err := s.filterable(at); err != nil {
		return nil, err
	}
	exprs := targetFilters(at, f, changed)
	for _, n := range nested {
		if !f.reachesOut() && at != "." && n != at && !strings.HasPrefix(n, at+"/") {
			continue
		}
		if err := s.filterable(n); err != nil {
			return nil, err
		}
		exprs = append(exprs, "!./"+n, "!./"+n+"/**")
	}
	args := make([]string, 0, 2*len(exprs))
	for _, e := range exprs {
		args = append(args, "--filter", e)
	}
	return args, nil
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
// narrows or widens them: none where at is that folder and f leaves its
// units whole.
func targetFilters(at string, f Flags, changed string) []string {
	var exprs []string
	switch {
	case at != ".":
		exprs = []string{"./" + at, "./" + at + "/**"}
	case f.WithDeps && !f.Affected:
		exprs = []string{".", "./**"}
	}
	switch {
	case f.Affected && len(exprs) == 0:
		exprs = []string{changed}
	case f.Affected:
		for i := range exprs {
			exprs[i] += " | " + changed
		}
	case f.WithDeps:
		for i := range exprs {
			exprs[i] = "{" + exprs[i] + "}"
		}
	}
	if f.WithDeps {
		for i := range exprs {
			exprs[i] += "..."
		}
	}
	return exprs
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
// from the repo's root, as the person gives paths (2.1.3); where Root is
// set, the root's own path from the top of its git work tree, where
// Terragrunt finds units; or, where Branch is set, the default branch
// --affected compares the current one with, which no filter holds where
// it holds ].
type UnfilterableError struct {
	Name   string
	Root   bool
	Branch bool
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

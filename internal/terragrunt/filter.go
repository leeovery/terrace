package terragrunt

import (
	"errors"
	"fmt"
	"strings"

	"github.com/leeovery/terrace/internal/unit"
)

// Flags widen or narrow a run's units, as Terragrunt's own filters would
// (spec 3.2.1, 3.2.3).
type Flags struct {
	// WithDeps takes the units the target's units depend on too.
	WithDeps bool
	// Affected takes only the target's units changed between main and the
	// current branch.
	Affected bool
}

// affectedFilter is --filter-affected's own filter: the units changed
// between main and the current branch (spec 3.2.3).
func affectedFilter() []string { return []string{"--filter", "[main...HEAD]"} }

// unitFilters are the --filter arguments that take target's units from the
// repo's root, the folder discovery runs in: its own folder and every
// folder below it, each with its dependencies where the flags say, as
// '{./unit}...' does (spec 3.2.1). The root's units are every unit, so it
// needs none.
func (f Flags) unitFilters(target unit.Path) ([]string, error) {
	paths, err := targetPaths(target)
	if err != nil {
		return nil, err
	}
	var args []string
	for _, p := range paths {
		if f.WithDeps {
			p = "{" + p + "}..."
		}
		args = append(args, "--filter", p)
	}
	return args, nil
}

// reachesOut reports whether the flags can take units outside the target.
func (f Flags) reachesOut() bool { return f.WithDeps }

// targetPaths are the path filters of target's folder and every folder
// below it, from the root: a path filter ending in ** takes no unit at its
// folder. The root's are none.
func targetPaths(target unit.Path) ([]string, error) {
	if target.IsRoot() {
		return nil, nil
	}
	if err := filterable(target); err != nil {
		return nil, err
	}
	return []string{"./" + target.String(), "./" + target.String() + "/**"}, nil
}

// ErrUnfilterable is returned, wrapped, for a path holding a character
// Terragrunt's filters read as syntax, so no filter names it alone.
var ErrUnfilterable = errors.New("a path holding filter syntax")

// filterSyntax are the characters Terragrunt's filters read as more than a
// path: globs, graph and git expressions, braces, negation, intersection
// and attributes.
const filterSyntax = "*?[]{}|!^=,"

func filterable(p unit.Path) error {
	if strings.ContainsAny(p.String(), filterSyntax) || strings.Contains(p.String(), "...") {
		return fmt.Errorf("%s: %w", p, ErrUnfilterable)
	}
	return nil
}

// runFilters are the --filter arguments that name exactly units, from the
// repo's root, the folder runs start in.
func runFilters(units []unit.Path) ([]string, error) {
	args := make([]string, 0, 2*len(units))
	for _, u := range units {
		if err := filterable(u); err != nil {
			return nil, err
		}
		f := "./" + u.String()
		if u.IsRoot() {
			f = "."
		}
		args = append(args, "--filter", f)
	}
	return args, nil
}

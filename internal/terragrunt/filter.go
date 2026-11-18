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

// filters are the --filter arguments that narrow or widen a discovery from
// the target's folder: --with-deps as {./**}..., --affected as
// [main...HEAD], which is --filter-affected's own filter, intersected with
// the target's units, and both as the affected units with their
// dependencies.
func (f Flags) filters() []string {
	const (
		under    = "./**"
		affected = "[main...HEAD]"
	)
	var filter string
	switch {
	case f.WithDeps && f.Affected:
		filter = under + " | " + affected + "..."
	case f.WithDeps:
		filter = "{" + under + "}..."
	case f.Affected:
		filter = under + " | " + affected
	default:
		return nil
	}
	return []string{"--filter", filter}
}

// reachesOut reports whether the flags can take units outside the target.
func (f Flags) reachesOut() bool { return f.WithDeps }

// ErrUnfilterable is returned, wrapped, for a unit whose path holds a
// character Terragrunt's filters read as syntax, so no filter names it
// alone.
var ErrUnfilterable = errors.New("a unit path holding filter syntax")

// filterSyntax are the characters Terragrunt's filters read as more than a
// path: globs, graph and git expressions, braces, negation, intersection
// and attributes.
const filterSyntax = "*?[]{}|!^=,"

// unitFilters are the --filter arguments that name exactly units, from the
// repo's root, the folder runs start in.
func unitFilters(units []unit.Path) ([]string, error) {
	args := make([]string, 0, 2*len(units))
	for _, u := range units {
		if strings.ContainsAny(u.String(), filterSyntax) || strings.Contains(u.String(), "...") {
			return nil, fmt.Errorf("%s: %w", u, ErrUnfilterable)
		}
		f := "./" + u.String()
		if u.IsRoot() {
			f = "."
		}
		args = append(args, "--filter", f)
	}
	return args, nil
}

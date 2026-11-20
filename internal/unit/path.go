// Package unit names units and folders by their path from the repo's root,
// the one name every clone and worktree of a repo shares.
package unit

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// Path is a slash path from the repo's root, clean and inside it: "." for
// the root itself. The zero Path is no path at all.
type Path struct {
	p string
}

// ErrInvalidPath is returned, wrapped, for a path that isn't one from the
// root: empty, absolute, or climbing out of it.
var ErrInvalidPath = errors.New("not a path from the repo's root")

// ParsePath reads a slash path from the root, cleaning it, so "./a/b/" and
// "a/x/../b" are both "a/b". It refuses an empty or absolute path, and one
// that climbs above the root.
func ParsePath(s string) (Path, error) {
	if s == "" || strings.HasPrefix(s, "/") {
		return Path{}, fmt.Errorf("%q: %w", s, ErrInvalidPath)
	}
	clean := path.Clean(s)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return Path{}, fmt.Errorf("%q: %w", s, ErrInvalidPath)
	}
	return Path{p: clean}, nil
}

// Root is the path of the root itself.
func Root() Path { return Path{p: "."} }

// String is the path as a slash path, "." for the root.
func (p Path) String() string { return p.p }

// IsZero reports whether p was never set.
func (p Path) IsZero() bool { return p.p == "" }

// IsRoot reports whether p is the root itself.
func (p Path) IsRoot() bool { return p.p == "." }

// Names are p's folder names from the root down, none for the root.
func (p Path) Names() []string {
	if p.IsZero() || p.IsRoot() {
		return nil
	}
	return strings.Split(p.p, "/")
}

// Base is p's last folder name, "." for the root.
func (p Path) Base() string { return path.Base(p.p) }

// Parent is the folder holding p, and false for the root, which has none.
func (p Path) Parent() (Path, bool) {
	if p.IsZero() || p.IsRoot() {
		return Path{}, false
	}
	return Path{p: path.Dir(p.p)}, true
}

// Join is the path of name inside p.
func (p Path) Join(name string) (Path, error) {
	return ParsePath(path.Join(p.p, name))
}

// Under reports whether p is base or a folder below it.
func (p Path) Under(base Path) bool {
	_, ok := below(base, p)
	return ok
}

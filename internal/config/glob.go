package config

import (
	"errors"
	"path"
	"strings"
)

// Glob is a tier's path glob, matched against a unit's slash path from the
// root a folder name at a time. Within a name, *, ? and [...] work as
// path.Match has them; a whole name of ** matches any number of folders,
// none included.
type Glob struct {
	pattern  string
	segments []string
}

const anyFolders = "**"

// ParseGlob reads pattern, refusing one that could never match a unit's
// path: an absolute one, an empty folder name, . or .., ** within a name,
// or a name path.Match can't read.
func ParseGlob(pattern string) (Glob, error) {
	if pattern == "" {
		return Glob{}, errors.New("a glob can't be empty")
	}
	if strings.HasPrefix(pattern, "/") {
		return Glob{}, errors.New("a glob is read from the root, so it can't start with /")
	}
	segments := strings.Split(pattern, "/")
	for _, s := range segments {
		if err := checkSegment(s); err != nil {
			return Glob{}, err
		}
	}
	return Glob{pattern: pattern, segments: segments}, nil
}

func checkSegment(s string) error {
	switch {
	case s == "":
		return errors.New("a glob can't hold an empty folder name, as // or a trailing / make")
	case s == "." || s == "..":
		return errors.New("a glob can't hold . or .. as a folder name")
	case s != anyFolders && strings.Contains(s, anyFolders):
		return errors.New("** matches whole folders, so it must be a folder name of its own")
	}
	if _, err := path.Match(s, ""); err != nil {
		return errors.New("a glob's [...] must be closed, and a \\ must escape a character")
	}
	return nil
}

func (g Glob) String() string { return g.pattern }

// Match reports whether unit, a slash path from the root, fits the glob.
// The root itself, ".", is a path of no folders.
func (g Glob) Match(unit string) bool {
	var names []string
	if unit != "." && unit != "" {
		names = strings.Split(unit, "/")
	}
	return matchSegments(g.segments, names)
}

func matchSegments(segments, names []string) bool {
	if len(segments) == 0 {
		return len(names) == 0
	}
	if segments[0] == anyFolders {
		for skip := 0; skip <= len(names); skip++ {
			if matchSegments(segments[1:], names[skip:]) {
				return true
			}
		}
		return false
	}
	if len(names) == 0 {
		return false
	}
	ok, _ := path.Match(segments[0], names[0])
	return ok && matchSegments(segments[1:], names[1:])
}

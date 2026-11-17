package config

import (
	"errors"
	"path"
	"strings"

	"github.com/leeovery/terrace/internal/unit"
)

// Glob is a tier's path glob, matched against a unit's path from the root a
// folder name at a time. Within a name, *, ? and [...] work as path.Match
// has them; a whole name of ** matches any number of folders, none
// included.
type Glob struct {
	pattern  string
	segments []string
}

const anyFolders = "**"

// ParseGlob reads pattern, refusing one that could never match a unit's
// path or that a shell would read otherwise: an absolute one, an empty
// folder name, . or .., ** within a name, braces, a [!...] class, or a name
// path.Match can't read. Repeated ** names read as one.
func ParseGlob(pattern string) (Glob, error) {
	if pattern == "" {
		return Glob{}, errors.New("a glob can't be empty")
	}
	if strings.HasPrefix(pattern, "/") {
		return Glob{}, errors.New("a glob is read from the root, so it can't start with /")
	}
	var segments []string
	for s := range strings.SplitSeq(pattern, "/") {
		if err := checkSegment(s); err != nil {
			return Glob{}, err
		}
		if s == anyFolders && len(segments) > 0 && segments[len(segments)-1] == anyFolders {
			continue
		}
		segments = append(segments, s)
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
	case strings.ContainsAny(s, "{}"):
		return errors.New("a glob has no {a,b} alternatives: give each as a glob of its own")
	case strings.Contains(s, "[!"):
		return errors.New("a glob's class is negated with [^...], not [!...]")
	}
	if _, err := path.Match(s, ""); err != nil {
		return errors.New("a glob's [...] must be closed, and a \\ must escape a character")
	}
	return nil
}

// String is the glob as written.
func (g Glob) String() string { return g.pattern }

// Match reports whether u fits the glob. The root itself is a path of no
// folders.
func (g Glob) Match(u unit.Path) bool {
	return matchSegments(g.segments, u.Names())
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

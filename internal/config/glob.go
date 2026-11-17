package config

import (
	"errors"
	"path"
	"strings"

	"golang.org/x/text/unicode/norm"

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
		segments = append(segments, norm.NFC.String(s))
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
// folders. Names compare composed, NFC, as the glob's do: a disk may
// list a name decomposed that terrace.hcl writes composed.
func (g Glob) Match(u unit.Path) bool {
	names := u.Names()
	for i, n := range names {
		names[i] = norm.NFC.String(n)
	}
	return matchSegments(g.segments, names)
}

// matchSegments walks the segments once, keeping at[k]: whether the
// segments so far can match names[:k]. Time is segments by names, however
// many ** the glob holds.
func matchSegments(segments, names []string) bool {
	at := make([]bool, len(names)+1)
	at[0] = true
	for _, s := range segments {
		next := make([]bool, len(names)+1)
		for k := range at {
			switch {
			case s == anyFolders:
				next[k] = at[k] || k > 0 && next[k-1]
			case k > 0 && at[k-1]:
				next[k], _ = path.Match(s, names[k-1])
			}
		}
		at = next
	}
	return at[len(names)]
}

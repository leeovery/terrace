package unit_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/unit"
)

// FuzzNames holds the property names exist for: no two units of a run read
// as one, and none reads as nothing. Each name, with the header, is its
// unit's path from the naming folder: the header's folders in its depths'
// order, the name's in the rest; from above the root, the root's own
// folder name first.
func FuzzNames(f *testing.F) {
	f.Add("infra", "acme-prod/production", "acme-prod/production/api/eu-west-1/database\nacme-prod/production/web/eu-west-1/cdn")
	f.Add("infra", "acme-prod", "acme-prod/production/api/eu-west-1/database\nacme-prod/production/api/eu-west-1/service")
	f.Add("infra", "a/x", "a/x\na/x/x")
	f.Add("infra", "a", "a/b\na/b/c\nd/e")
	f.Add("infra", ".", ".\nx")
	f.Add("x", ".", ".\nx\nx/x")
	f.Fuzz(func(t *testing.T, rootName, target, list string) {
		tp, err := unit.ParsePath(target)
		if err != nil || rootName == "" || rootName == "." || rootName == ".." || strings.Contains(rootName, "/") {
			return
		}
		var units []unit.Path
		for s := range strings.SplitSeq(list, "\n") {
			p, err := unit.ParsePath(s)
			if err != nil || slices.Contains(units, p) {
				continue
			}
			units = append(units, p)
		}

		got := unit.Names(rootName, tp, units)

		seen := map[string]unit.Path{}
		for i, name := range got.Names {
			if name == "" {
				t.Fatalf("Names(%s, %v) named %s nothing", tp, units, units[i])
			}
			if other, ok := seen[name]; ok {
				t.Fatalf("Names(%s, %v) named both %s and %s %q", tp, units, other, units[i], name)
			}
			seen[name] = units[i]
			rel := fromFolder(got.From, units[i])
			if got.AboveRoot {
				rel = append([]string{rootName}, rel...)
			}
			if len(rel) == 0 {
				continue
			}
			parts := strings.Split(name, "/")
			if len(got.Header)+len(parts) != len(rel) || !inOrder(got.Header, rel) || !inOrder(parts, rel) {
				t.Fatalf("Names(%s, %v) named %s %q under header %q, not its path %q from %s", tp, units, units[i], name, got.Header, rel, got.From)
			}
		}
	})
}

// fromFolder are u's folder names below folder.
func fromFolder(folder, u unit.Path) []string {
	return u.Names()[len(folder.Names()):]
}

// inOrder reports whether sub's names are among all's, in all's order.
func inOrder(sub, all []string) bool {
	i := 0
	for _, name := range all {
		if i < len(sub) && sub[i] == name {
			i++
		}
	}
	return i == len(sub)
}

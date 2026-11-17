package unit_test

import (
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/unit"
)

func FuzzParsePath(f *testing.F) {
	for _, seed := range []string{"acme-prod/production/api", "./a/b/", "a/x/../b", ".", "..", "a/../..", "/abs", ""} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		p, err := unit.ParsePath(s)
		if err != nil {
			return
		}
		if p.IsZero() {
			t.Fatalf("ParsePath(%q) = the zero Path with no error", s)
		}
		again, err := unit.ParsePath(p.String())
		if err != nil || again != p {
			t.Errorf("ParsePath(%q) = %q, which reads back as %q, %v", s, p, again, err)
		}
		names := p.Names()
		if p.IsRoot() != (len(names) == 0) {
			t.Errorf("ParsePath(%q) = %q: root %v with names %q", s, p, p.IsRoot(), names)
		}
		if slices.ContainsFunc(names, func(n string) bool { return n == "" || n == "." || n == ".." }) {
			t.Errorf("ParsePath(%q) has names %q, want none empty, . or ..", s, names)
		}
		if parent, ok := p.Parent(); ok {
			if joined, err := parent.Join(p.Base()); err != nil || joined != p {
				t.Errorf("ParsePath(%q): its parent %q joined with %q = %q, %v, want it back", s, parent, p.Base(), joined, err)
			}
		}
	})
}

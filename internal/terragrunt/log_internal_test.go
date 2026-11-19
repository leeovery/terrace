package terragrunt

import (
	"testing"

	"github.com/leeovery/terrace/internal/unit"
)

// A path in Terragrunt's words names the deepest of the run's units whose
// folder holds it, so a unit nested in another's folder is named by its
// own paths alone: quoted, bracketed or ending a sentence. A path that
// could be a unit's folder cut short at a space in its name names none,
// nor does a path outside the root or a relative one.
func TestNamesReadsTheDeepestUnitAPathIsIn(t *testing.T) {
	parse := func(s string) unit.Path {
		p, err := unit.ParsePath(s)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	app, sub, spaced := parse("acme-prod/app"), parse("acme-prod/app/sub"), parse("acme-prod/app/my sub")
	r := logReader{Root: "/srv/infra", Units: []unit.Path{app, sub, spaced}}
	tests := []struct {
		name string
		said string
		// want is the unit said names, the zero Path for none.
		want unit.Path
	}{
		{"by its own file, quoted", "'/srv/infra/acme-prod/app/terragrunt.hcl' failed", app},
		{"by its cache, ending a sentence", "in /srv/infra/acme-prod/app/.terragrunt-cache/x/y.", app},
		{"by a folder beside the nested unit's", "/srv/infra/acme-prod/app/subnet/main.tf is broken", app},
		{"by the nested unit's file", "/srv/infra/acme-prod/app/sub/terragrunt.hcl is a dependency", sub},
		{"by the nested unit's folder, bracketed", "(see /srv/infra/acme-prod/app/sub)", sub},
		{"by the nested unit's folder, in square brackets", "[/srv/infra/acme-prod/app/sub]", sub},
		{"by a nested folder whose name holds a space", "/srv/infra/acme-prod/app/my sub/terragrunt.hcl is a dependency", unit.Path{}},
		{"by a relative path", "acme-prod/app/sub/terragrunt.hcl failed", unit.Path{}},
		{"by a path outside the root", "/srv/other/acme-prod/app/terragrunt.hcl failed", unit.Path{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, u := range r.Units {
				if got := r.names(tt.said, u); got != (u == tt.want) {
					t.Errorf("names(%q, %s) = %v, want %v", tt.said, u, got, u == tt.want)
				}
			}
		})
	}
}

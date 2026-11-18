package unit_test

import (
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/unit"
)

func paths(t *testing.T, ss ...string) []unit.Path {
	t.Helper()
	out := make([]unit.Path, len(ss))
	for i, s := range ss {
		p, err := unit.ParsePath(s)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = p
	}
	return out
}

func TestNamesTakeOutTheFoldersEveryUnitShares(t *testing.T) {
	tests := []struct {
		name       string
		target     string
		units      []string
		wantNames  []string
		wantHeader []string
	}{
		{
			name:   "names the region once for units all in it",
			target: "acme-prod/production",
			units: []string{
				"acme-prod/production/api/eu-west-1/database",
				"acme-prod/production/api/eu-west-1/service",
				"acme-prod/production/web/eu-west-1/cdn",
			},
			wantNames:  []string{"api/database", "api/service", "web/cdn"},
			wantHeader: []string{"eu-west-1"},
		},
		{
			name:   "keeps the region in each name across two regions",
			target: "acme-prod/production",
			units: []string{
				"acme-prod/production/api/eu-west-1/database",
				"acme-prod/production/api/us-east-1/database",
			},
			wantNames:  []string{"eu-west-1/database", "us-east-1/database"},
			wantHeader: []string{"api"},
		},
		{
			name:       "takes out every shared depth, a unit's own folder kept",
			target:     "acme-prod",
			units:      []string{"acme-prod/production/api/eu-west-1/database", "acme-prod/production/api/eu-west-1/service"},
			wantNames:  []string{"database", "service"},
			wantHeader: []string{"production", "api", "eu-west-1"},
		},
		{
			name:       "names a unit that is the target by its own folder",
			target:     "acme-prod/production/api/eu-west-1/database",
			units:      []string{"acme-prod/production/api/eu-west-1/database"},
			wantNames:  []string{"database"},
			wantHeader: nil,
		},
		{
			name:       "keeps a folder that is one unit's last though the others share it",
			target:     "acme",
			units:      []string{"acme/a/b", "acme/a/b/c"},
			wantNames:  []string{"b", "b/c"},
			wantHeader: []string{"a"},
		},
		{
			name:       "shares nothing at a depth one unit doesn't reach",
			target:     "acme",
			units:      []string{"acme/x", "acme/y/z"},
			wantNames:  []string{"x", "y/z"},
			wantHeader: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := paths(t, tt.target)[0]

			got := unit.Names("infra", target, paths(t, tt.units...))

			if !slices.Equal(got.Names, tt.wantNames) || !slices.Equal(got.Header, tt.wantHeader) {
				t.Errorf("Names(%s, %q) = %q with header %q, want %q with header %q",
					tt.target, tt.units, got.Names, got.Header, tt.wantNames, tt.wantHeader)
			}
			if got.From != target {
				t.Errorf("Names(%s, %q) read names from %s, want the target", tt.target, tt.units, got.From)
			}
		})
	}
}

// --with-deps brings in a unit outside the target, and every unit is then
// named from the folder they all share.
func TestNamesReadFromTheSharedFolderWhereADependencyIsOutsideTheTarget(t *testing.T) {
	target := paths(t, "acme-prod/production/api")[0]
	units := paths(t,
		"acme-prod/production/platform/eu-west-1/vpc",
		"acme-prod/production/api/eu-west-1/database",
	)

	got := unit.Names("infra", target, units)

	if want := paths(t, "acme-prod/production")[0]; got.From != want {
		t.Errorf("Names(%s, %q) read names from %s, want %s", target, units, got.From, want)
	}
	if want := []string{"platform/vpc", "api/database"}; !slices.Equal(got.Names, want) {
		t.Errorf("Names(%s, %q) = %q, want %q", target, units, got.Names, want)
	}
	if want := []string{"eu-west-1"}; !slices.Equal(got.Header, want) {
		t.Errorf("Names(%s, %q) header = %q, want %q", target, units, got.Header, want)
	}
}

// The root's own unit is named for the root's folder, never "."; beside
// others, every name is read from the folder above the root, so a unit
// inside it of the root's own name is named apart.
func TestNamesNameTheRootsUnitForItsFolder(t *testing.T) {
	tests := []struct {
		name      string
		units     []string
		wantNames []string
		wantAbove bool
	}{
		{"alone", []string{"."}, []string{"infra"}, false},
		{"beside units inside it", []string{".", "acme-prod/a"}, []string{"infra", "infra/acme-prod/a"}, true},
		{"beside a unit of the root's own name", []string{".", "infra"}, []string{"infra", "infra/infra"}, true},
		{"absent, names read from the root", []string{"infra", "acme-prod/a"}, []string{"infra", "acme-prod/a"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unit.Names("infra", unit.Root(), paths(t, tt.units...))

			if !slices.Equal(got.Names, tt.wantNames) || got.AboveRoot != tt.wantAbove || !got.From.IsRoot() || got.Header != nil {
				t.Errorf("Names(infra, ., %q) = %q from %s, above the root %v, header %q; want %q, above the root %v, no header",
					tt.units, got.Names, got.From, got.AboveRoot, got.Header, tt.wantNames, tt.wantAbove)
			}
		})
	}
}

func TestSharedIsTheDeepestFolderAboveEveryPath(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
		want  string
	}{
		{"of one unit, the unit", []string{"a/b/c"}, "a/b/c"},
		{"of siblings, their folder", []string{"a/b/c", "a/b/d"}, "a/b"},
		{"of a unit and one inside it, the unit", []string{"a/b", "a/b/c"}, "a/b"},
		{"of different accounts, the root", []string{"acme-prod/x", "acme-staging/x"}, "."},
		{"of nothing, the root", nil, "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := unit.Shared(paths(t, tt.paths...)); got.String() != tt.want {
				t.Errorf("Shared(%q) = %s, want %s", tt.paths, got, tt.want)
			}
		})
	}
}

func TestRowsJoinAChainOfFoldersEachHoldingOneFolder(t *testing.T) {
	units := paths(t,
		"acme-prod/production/api/eu-west-1/database",
		"acme-prod/production/api/eu-west-1/service",
		"acme-prod/production/data/eu-west-1/etl",
		"acme-prod/production/data/eu-west-1/stream",
		"acme-prod/production/dns/eu-west-1/zones",
		"acme-prod/production/edge",
	)
	folder := paths(t, "acme-prod/production")[0]

	got := unit.Rows(units, folder)

	want := []unit.Row{
		{Chain: []string{"api", "eu-west-1"}, Path: paths(t, "acme-prod/production/api/eu-west-1")[0]},
		{Chain: []string{"data", "eu-west-1"}, Path: paths(t, "acme-prod/production/data/eu-west-1")[0]},
		{Chain: []string{"dns", "eu-west-1"}, Path: paths(t, "acme-prod/production/dns/eu-west-1")[0]},
		{Chain: []string{"edge"}, Path: paths(t, "acme-prod/production/edge")[0], Unit: true},
	}
	if !slices.EqualFunc(got, want, rowEqual) {
		t.Errorf("Rows(%s) = %v, want %v", folder, got, want)
	}
}

// A folder that's a unit ends a chain, even with folders of units inside.
func TestRowsStopAChainAtAUnit(t *testing.T) {
	units := paths(t, "a/b", "a/b/c/d")

	got := unit.Rows(units, unit.Root())

	want := []unit.Row{{Chain: []string{"a"}, Path: paths(t, "a")[0]}}
	if !slices.EqualFunc(got, want, rowEqual) {
		t.Errorf("Rows(.) = %v, want %v", got, want)
	}
	if inner := unit.Rows(units, paths(t, "a")[0]); len(inner) != 1 || !inner[0].Unit || inner[0].Path.String() != "a/b" {
		t.Errorf("Rows(a) = %v, want the unit a/b alone", inner)
	}
}

func rowEqual(a, b unit.Row) bool {
	return slices.Equal(a.Chain, b.Chain) && a.Path == b.Path && a.Unit == b.Unit
}

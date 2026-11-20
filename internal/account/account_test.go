package account_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func localsGuard(t *testing.T) *account.Guard {
	t.Helper()
	return guardOf(t, "account.hcl", "locals.account_id")
}

func guardOf(t *testing.T, file, attribute string) *account.Guard {
	t.Helper()
	f, err := account.ParseGuardFile(file)
	if err != nil {
		t.Fatal(err)
	}
	at, err := account.ParseAttributePath(attribute)
	if err != nil {
		t.Fatal(err)
	}
	return &account.Guard{File: f, Attribute: at}
}

// tree writes files, slash paths from a new root to their contents, and
// returns the root's folder.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return root
}

func paths(t *testing.T, ss ...string) []unit.Path {
	t.Helper()
	ps := make([]unit.Path, len(ss))
	for i, s := range ss {
		p, err := unit.ParsePath(s)
		if err != nil {
			t.Fatal(err)
		}
		ps[i] = p
	}
	return ps
}

func accountFile(id string) string {
	return "locals {\n  account_name = \"ignored\"\n  account_id   = \"" + id + "\"\n}\n"
}

func find(t *testing.T, in account.Input) map[unit.Path]account.Account {
	t.Helper()
	got, err := account.Find(in)
	if err != nil {
		t.Fatalf("Find error = %v", err)
	}
	return got
}

func TestFindTakesTheNearestGuardFileAbove(t *testing.T) {
	dir := tree(t, map[string]string{
		"acme-prod/account.hcl":                    accountFile("111122223333"),
		"acme-prod/production/sandbox/account.hcl": accountFile("444455556666"),
		"acme-staging/account.hcl": "include \"root\" {\n  path = find_in_parent_folders(\"root.hcl\")\n}\n\n" +
			accountFile("777788889999"),
	})
	units := paths(t, "acme-prod/production/api", "acme-prod/production/db", "acme-prod/production/sandbox/app", "acme-staging/app", "loose/app")

	got := find(t, account.Input{Root: openRoot(t, dir), RootName: "infra", Guard: localsGuard(t), Units: units})

	prod := account.Account{Name: "acme-prod", Dir: paths(t, "acme-prod")[0], File: paths(t, "acme-prod/account.hcl")[0], ID: "111122223333"}
	sandbox := account.Account{
		Name: "sandbox",
		Dir:  paths(t, "acme-prod/production/sandbox")[0],
		File: paths(t, "acme-prod/production/sandbox/account.hcl")[0],
		ID:   "444455556666",
	}
	staging := account.Account{Name: "acme-staging", Dir: paths(t, "acme-staging")[0], File: paths(t, "acme-staging/account.hcl")[0], ID: "777788889999"}
	want := map[unit.Path]account.Account{
		units[0]: prod,
		units[1]: prod,
		units[2]: sandbox,
		units[3]: staging,
	}
	if !maps.Equal(got, want) {
		t.Errorf("Find =\n%v\nwant\n%v", got, want)
	}
}

// D4: the search starts at the unit's parent, as find_in_parent_folders does.
func TestFindLooksStrictlyAboveTheUnit(t *testing.T) {
	dir := tree(t, map[string]string{"acme-prod/account.hcl": accountFile("111122223333")})
	units := paths(t, "acme-prod")

	got := find(t, account.Input{Root: openRoot(t, dir), RootName: "infra", Guard: localsGuard(t), Units: units})

	if a, ok := got[units[0]]; ok {
		t.Errorf("account of acme-prod = %+v, want none: its own folder's file isn't above it", a)
	}
}

// D5: a guard file at the root names its account after the repo.
func TestFindNamesARootAccountAfterTheRepo(t *testing.T) {
	dir := tree(t, map[string]string{"account.hcl": accountFile("111122223333")})
	units := paths(t, "app", "acme-prod/app")

	got := find(t, account.Input{Root: openRoot(t, dir), RootName: "infra", Guard: localsGuard(t), Units: units})

	want := account.Account{Name: "infra", Dir: unit.Root(), File: paths(t, "account.hcl")[0], ID: "111122223333"}
	for _, u := range units {
		t.Run(u.String(), func(t *testing.T) {
			if got[u] != want {
				t.Errorf("account of %s = %+v, want %+v", u, got[u], want)
			}
		})
	}
}

func TestFindReadsATopLevelAttribute(t *testing.T) {
	dir := tree(t, map[string]string{"acme-prod/env.hcl": "account_id = \"111122223333\"\n"})
	units := paths(t, "acme-prod/app")
	g := guardOf(t, "env.hcl", "account_id")

	got := find(t, account.Input{Root: openRoot(t, dir), RootName: "infra", Guard: g, Units: units})

	if a := got[units[0]]; a.ID != "111122223333" {
		t.Errorf("account of acme-prod/app = %+v, want ID 111122223333", a)
	}
}

func TestFindWithoutAGuardHasNoAccounts(t *testing.T) {
	dir := tree(t, map[string]string{"acme-prod/account.hcl": accountFile("111122223333")})

	got := find(t, account.Input{Root: openRoot(t, dir), RootName: "infra", Units: paths(t, "acme-prod/app")})

	if len(got) != 0 {
		t.Errorf("Find with no guard = %v, want no accounts", got)
	}
}

func checkDiagnostic(t *testing.T, err error, file string, line int, summary string) {
	t.Helper()
	diagErr, ok := errors.AsType[*hcldiag.Error](err)
	if !ok {
		t.Fatalf("Find error = %v, want a *hcldiag.Error", err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
	}
	first := diagErr.Diagnostics[0]
	if first.Subject == nil || first.Subject.Filename != file || first.Subject.Start.Line != line || first.Summary != summary {
		t.Errorf("first diagnostic %q at %v, want %q at %s line %d", first.Summary, first.Subject, summary, file, line)
	}
}

func TestFindRefusesAnIDItCantRead(t *testing.T) {
	tests := []struct {
		name    string
		content string
		line    int
		summary string
	}{
		{"one digit short", accountFile("11112222333"), 3, "Invalid account ID"},
		{"not digits", accountFile("1111-2222-3333"), 3, "Invalid account ID"},
		{"a number", "locals {\n  account_id = 111122223333\n}\n", 2, "Invalid account ID"},
		{"an expression giving a string", "locals {\n  account_id = true ? 1.11122223333e11 : \"\"\n}\n", 2, "Invalid account ID"},
		{"a template of a literal", "locals {\n  account_id = \"${\"111122223333\"}\"\n}\n", 2, "Invalid account ID"},
		{"a reference", "locals {\n  id         = \"111122223333\"\n  account_id = local.id\n}\n", 3, "Unreadable account ID"},
		{"a function", "locals {\n  account_id = get_aws_account_id()\n}\n", 2, "Unreadable account ID"},
		{"a template", "locals {\n  account_id = \"${local.id}\"\n}\n", 2, "Unreadable account ID"},
		{"none there", "locals {\n  region = \"eu-west-1\"\n}\n", 1, "No account ID"},
		{"two there", "locals {\n  account_id = \"111122223333\"\n}\nlocals {\n  account_id = \"111122223333\"\n}\n", 5, "Duplicate account ID"},
		{"bad HCL", "locals {\n  account_id = \n}\n", 2, "Invalid expression"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tree(t, map[string]string{"acme-prod/account.hcl": tt.content})

			_, err := account.Find(account.Input{Root: openRoot(t, dir), RootName: "infra", Guard: localsGuard(t), Units: paths(t, "acme-prod/app")})

			checkDiagnostic(t, err, "acme-prod/account.hcl", tt.line, tt.summary)
		})
	}
}

// A guard file that's there but can't be read stops the search: its units
// never take the account above it.
func TestFindRefusesALinkLeadingNowhere(t *testing.T) {
	dir := tree(t, map[string]string{"account.hcl": accountFile("111122223333")})
	if err := os.MkdirAll(filepath.Join(dir, "acme-prod"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "gone.hcl"), filepath.Join(dir, "acme-prod", "account.hcl")); err != nil {
		t.Fatal(err)
	}

	_, err := account.Find(account.Input{Root: openRoot(t, dir), RootName: "infra", Guard: localsGuard(t), Units: paths(t, "acme-prod/app")})

	checkDiagnostic(t, err, "acme-prod/account.hcl", 1, "Unreadable guard file")
}

func TestFindRefusesALinkLeadingOutOfTheRoot(t *testing.T) {
	outside := tree(t, map[string]string{"account.hcl": accountFile("111122223333")})
	dir := tree(t, nil)
	if err := os.MkdirAll(filepath.Join(dir, "acme-prod"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "account.hcl"), filepath.Join(dir, "acme-prod", "account.hcl")); err != nil {
		t.Fatal(err)
	}

	_, err := account.Find(account.Input{Root: openRoot(t, dir), RootName: "infra", Guard: localsGuard(t), Units: paths(t, "acme-prod/app")})

	checkDiagnostic(t, err, "acme-prod/account.hcl", 1, "Unreadable guard file")
}

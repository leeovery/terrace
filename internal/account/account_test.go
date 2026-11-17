package account_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
)

var accountGuard = &config.Guard{File: "account.hcl", Attribute: "locals.account_id"}

// tree writes files, slash paths from a new root to their contents, and
// returns the root.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func accountFile(id string) string {
	return "locals {\n  account_name = \"ignored\"\n  account_id   = \"" + id + "\"\n}\n"
}

func TestAccounts(t *testing.T) {
	root := tree(t, map[string]string{
		"acme-prod/account.hcl":                           accountFile("111122223333"),
		"acme-prod/production/api/terragrunt.hcl":         "",
		"acme-prod/production/sandbox/account.hcl":        accountFile("444455556666"),
		"acme-prod/production/sandbox/app/terragrunt.hcl": "",
		"acme-staging/account.hcl":                        "include \"root\" {\n  path = find_in_parent_folders(\"root.hcl\")\n}\n\n" + accountFile("777788889999"),
		"loose/app/terragrunt.hcl":                        "",
	})
	units := []string{"acme-prod/production/api", "acme-prod/production/db", "acme-prod/production/sandbox/app", "acme-staging/app", "acme-prod", "loose/app"}

	got, err := account.Accounts(root, accountGuard, units)
	if err != nil {
		t.Fatal(err)
	}
	prod := &account.Account{Name: "acme-prod", Dir: "acme-prod", File: "acme-prod/account.hcl", ID: "111122223333"}
	sandbox := &account.Account{Name: "sandbox", Dir: "acme-prod/production/sandbox", File: "acme-prod/production/sandbox/account.hcl", ID: "444455556666"}
	staging := &account.Account{Name: "acme-staging", Dir: "acme-staging", File: "acme-staging/account.hcl", ID: "777788889999"}
	want := map[string]*account.Account{
		"acme-prod/production/api":         prod,
		"acme-prod/production/db":          prod,
		"acme-prod/production/sandbox/app": sandbox,
		"acme-staging/app":                 staging,
		"acme-prod":                        prod,
		"loose/app":                        nil,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Accounts =\n%v\nwant\n%v", got, want)
	}
}

func TestAccountsAtTheRoot(t *testing.T) {
	root := tree(t, map[string]string{"account.hcl": accountFile("111122223333")})
	got, err := account.Accounts(root, accountGuard, []string{".", "app"})
	if err != nil {
		t.Fatal(err)
	}
	want := &account.Account{Name: filepath.Base(root), Dir: ".", File: "account.hcl", ID: "111122223333"}
	for _, u := range []string{".", "app"} {
		if !reflect.DeepEqual(got[u], want) {
			t.Errorf("account of %s = %+v, want %+v", u, got[u], want)
		}
	}
}

func TestAccountsReadsAnyDottedPath(t *testing.T) {
	root := tree(t, map[string]string{
		"acme-prod/env.hcl": "account_id = \"111122223333\"\n",
	})
	got, err := account.Accounts(root, &config.Guard{File: "env.hcl", Attribute: "account_id"}, []string{"acme-prod/app"})
	if err != nil {
		t.Fatal(err)
	}
	if a := got["acme-prod/app"]; a == nil || a.ID != "111122223333" {
		t.Errorf("account = %+v, want ID 111122223333", a)
	}
}

func TestAccountsWithoutAGuard(t *testing.T) {
	root := tree(t, map[string]string{"acme-prod/account.hcl": accountFile("111122223333")})
	got, err := account.Accounts(root, nil, []string{"acme-prod/app"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]*account.Account{"acme-prod/app": nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("Accounts with no guard = %v, want no accounts", got)
	}
}

func TestAccountsRefusesAnIDItCantRead(t *testing.T) {
	tests := []struct {
		name    string
		content string
		line    int
		summary string
	}{
		{"too short", accountFile("11112222333"), 3, "Invalid account ID"},
		{"not digits", accountFile("1111-2222-3333"), 3, "Invalid account ID"},
		{"a number", "locals {\n  account_id = 111122223333\n}\n", 2, "Invalid account ID"},
		{"a reference", "locals {\n  id         = \"111122223333\"\n  account_id = local.id\n}\n", 3, "Unreadable account ID"},
		{"a function", "locals {\n  account_id = get_aws_account_id()\n}\n", 2, "Unreadable account ID"},
		{"a template", "locals {\n  account_id = \"${local.id}\"\n}\n", 2, "Unreadable account ID"},
		{"missing", "locals {\n  region = \"eu-west-1\"\n}\n", 1, "No account ID"},
		{"twice", "locals {\n  account_id = \"111122223333\"\n}\nlocals {\n  account_id = \"111122223333\"\n}\n", 5, "Duplicate account ID"},
		{"bad HCL", "locals {\n  account_id = \n}\n", 2, "Invalid expression"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := tree(t, map[string]string{"acme-prod/account.hcl": tt.content})
			_, err := account.Accounts(root, accountGuard, []string{"acme-prod/app"})
			cfgErr, ok := errors.AsType[*config.Error](err)
			if !ok {
				t.Fatalf("Accounts error = %v, want a *config.Error", err)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
				t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
			}
			first := cfgErr.Diagnostics[0]
			if first.Subject == nil || first.Subject.Filename != "acme-prod/account.hcl" || first.Subject.Start.Line != tt.line {
				t.Errorf("first diagnostic %q at %v, want acme-prod/account.hcl line %d", first.Summary, first.Subject, tt.line)
			}
			if tt.summary != "" && first.Summary != tt.summary {
				t.Errorf("first diagnostic = %q: %s, want %q", first.Summary, first.Detail, tt.summary)
			}
		})
	}
}

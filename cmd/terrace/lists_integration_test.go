//go:build integration

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// listed is a unit as ls --json gives it, as far as the tests read it.
type listed struct {
	Unit      string `json:"unit"`
	Tier      string `json:"tier"`
	Excluded  bool   `json:"excluded"`
	LastApply *struct {
		Run string `json:"run"`
	} `json:"last_apply"`
}

// 3.1.7, 3.4.15: output reads each unit's outputs from its state, by name,
// and names the unit its exclude block leaves out.
func TestE2EOutput(t *testing.T) {
	w := newWorld(t, "applied")

	code, out := w.terrace("output", "acme-shared/shared", "--json")

	got := decode[struct {
		Units []struct {
			Unit    string         `json:"unit"`
			Outputs map[string]any `json:"outputs"`
		} `json:"units"`
		Excluded []string `json:"excluded"`
	}](t, out)
	if code != 0 || len(got.Units) == 0 || !slices.Equal(got.Excluded, []string{"acme-shared/shared/network/eu-west-1/transit"}) {
		t.Errorf("terrace output --json = %d, %s; want 0, every unit's outputs, and transit excluded", code, out)
	}
	w.golden("output", out)
}

// 2.S9, 3.4.14: ls lists a stack's generated units, matched to tiers by
// their generated paths, and a unit's last apply from the kept runs.
func TestE2ELsListsAStacksUnits(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", stagingVPC)
	w.wait(r.Code, 0)

	code, out := w.terrace("ls", "acme-staging/staging", "--json")

	units := decode[struct {
		Units []listed `json:"units"`
	}](t, out).Units
	worker := slices.IndexFunc(units, func(u listed) bool {
		return u.Unit == "acme-staging/staging/queue/eu-west-1/.terragrunt-stack/worker"
	})
	vpc := slices.IndexFunc(units, func(u listed) bool { return u.Unit == stagingVPC })
	if code != 0 || worker < 0 || units[worker].Tier != "staging" || vpc < 0 || units[vpc].LastApply == nil || units[vpc].LastApply.Run != string(r.Code) {
		t.Errorf("terrace ls --json = %d, %s; want the stack's worker in tier staging, and vpc applied by %s", code, out, r.Code)
	}
	w.golden("ls", out, r.Code)
}

// 3.1.16, 3.4.13, 5.7, 5.S17: accounts lists each account's login, its
// delete sign-in and whether its everyday credentials can delete; a
// signed-out account is a fact on its row, and the write-access check's
// answer is kept for the day in the state folder.
func TestE2EAccounts(t *testing.T) {
	w := newWorld(t, "fresh")
	demo := `{"signed_out": ["acme-shared"], "can_delete": ["111122223333"]}`
	if err := os.WriteFile(filepath.Join(w.dir, "home", ".aws", "terrace-demo.json"), []byte(demo), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out := w.terrace("accounts", "--json")

	got := decode[struct {
		Accounts []struct {
			Name      string `json:"name"`
			SignedIn  bool   `json:"signed_in"`
			CanDelete *bool  `json:"can_delete"`
		} `json:"accounts"`
	}](t, out)
	if code != 0 || len(got.Accounts) != 3 {
		t.Fatalf("terrace accounts --json = %d, %s; want 0 and the three accounts", code, out)
	}
	for _, a := range got.Accounts {
		if signedOut := a.Name == "acme-shared"; a.SignedIn == signedOut {
			t.Errorf("%s signed in %t, want %t", a.Name, a.SignedIn, !signedOut)
		}
		if canDelete := a.Name == "acme-prod"; a.SignedIn && (a.CanDelete == nil || *a.CanDelete != canDelete) {
			t.Errorf("%s can_delete %v, want %t", a.Name, a.CanDelete, canDelete)
		}
	}
	w.golden("accounts", out)
	if _, err := os.Stat(filepath.Join(w.dir, "home", ".local", "state", "terrace", "write-access.json")); err != nil {
		t.Errorf("the write-access check's answers aren't kept in the state folder: %v", err)
	}
}

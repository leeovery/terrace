//go:build integration

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	transit = "acme-shared/shared/network/eu-west-1/transit"
	worker  = "acme-staging/staging/queue/eu-west-1/.terragrunt-stack/worker"
)

// listed is a unit as ls --json gives it, as far as the tests read it.
type listed struct {
	Unit     string `json:"unit"`
	Tier     string `json:"tier"`
	Excluded *struct {
		Reason string `json:"reason"`
		Run    string `json:"run"`
	} `json:"excluded"`
	LastApply *struct {
		Run string `json:"run"`
	} `json:"last_apply"`
}

func lsUnits(t *testing.T, out string) map[string]listed {
	t.Helper()
	units := map[string]listed{}
	for _, u := range decode[struct {
		Units []listed `json:"units"`
	}](t, out).Units {
		units[u.Unit] = u
	}
	return units
}

// 3.1.7, 3.4.15: output reads each unit's outputs from its state, by name,
// in one Terragrunt call, which leaves out the unit its exclude block
// does, with its reason.
func TestE2EOutput(t *testing.T) {
	w := newWorld(t, "applied")

	code, out := w.terrace("output", "acme-shared/shared", "--json")

	type read struct {
		Unit    string         `json:"unit"`
		Result  string         `json:"result"`
		Reason  string         `json:"reason"`
		Outputs map[string]any `json:"outputs"`
	}
	reads := map[string]read{}
	for _, u := range decode[struct {
		Units []read `json:"units"`
	}](t, out).Units {
		reads[u.Unit] = u
	}
	zones := reads["acme-shared/shared/dns/eu-west-1/zones"]
	if code != 0 || reads[transit].Result != "excluded" || reads[transit].Reason != "exclude block" || zones.Outputs["zone_id"] == nil {
		t.Errorf("terrace output --json = %d, %s; want 0, zones' zone_id, and transit left out by its exclude block", code, out)
	}
	w.golden("output", out)
}

// 2.S9, 3.4.14: ls lists a stack's generated units, matched to a tier by
// their generated paths alone, and a unit's last apply from the kept runs.
func TestE2ELsListsAStacksUnits(t *testing.T) {
	w := newWorld(t, "fresh")
	w.edit("terrace.hcl", "tier \"staging\" {", "tier \"queue\" {\n  match = [\"*/staging/queue/*/.terragrunt-stack/**\"]\n}\n\ntier \"staging\" {")
	r := w.start("apply", stagingVPC)
	w.wait(r.Code, 0)

	code, out := w.terrace("ls", "acme-staging/staging", "--json")

	units := lsUnits(t, out)
	if vpc := units[stagingVPC]; code != 0 || units[worker].Tier != "queue" || vpc.Tier != "staging" || vpc.LastApply == nil || vpc.LastApply.Run != string(r.Code) {
		t.Errorf("terrace ls --json = %d, %s; want the stack's worker in tier queue, and vpc in staging, applied by %s", code, out, r.Code)
	}
	w.golden("ls", out, r.Code)
}

// 3.4.14: ls says a unit is excluded as Terragrunt's report said in the
// newest kept run over it, with its reason and that run, never a new find.
func TestE2ELsSaysWhatTheNewestRunLeftOut(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("plan", "acme-shared/shared")
	w.asked(r.Code, 1)

	code, out := w.terrace("ls", "acme-shared/shared", "--json")

	units := lsUnits(t, out)
	if x := units[transit].Excluded; code != 0 || x == nil || x.Reason != "exclude block" || x.Run != string(r.Code) ||
		units["acme-shared/shared/dns/eu-west-1/zones"].Excluded != nil {
		t.Errorf("terrace ls --json = %d, %s; want transit left out of %s by its exclude block, zones not", code, out, r.Code)
	}
}

// 3.1.3: bare terrace with stdout no terminal prints that no run is going
// and each account's login, the signed-out one's command under them.
func TestE2EBareTerracePrintsTheLogins(t *testing.T) {
	w := newWorld(t, "fresh")
	demo := `{"signed_out": ["acme-shared-apply"]}`
	if err := os.WriteFile(filepath.Join(w.dir, "home", ".aws", "terrace-demo.json"), []byte(demo), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out := w.terrace()

	for _, want := range []string{"no runs going or waiting", "✓ acme-prod", "✗ acme-shared signed out; to sign in:", "aws sso login"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("terrace = %d, printed\n%s\nwant %q in it", code, out, want)
		}
	}
}

// 3.1.16, 3.4.13, 5.7, 5.S17: accounts lists each account with every
// everyday profile's login and write-access check, a signed-out apply
// profile a fact on its row, and its delete sign-in; the check's answers
// are kept for the day in the state folder.
func TestE2EAccounts(t *testing.T) {
	w := newWorld(t, "fresh")
	demo := `{"signed_out": ["acme-shared-apply"], "can_delete": ["111122223333"]}`
	if err := os.WriteFile(filepath.Join(w.dir, "home", ".aws", "terrace-demo.json"), []byte(demo), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out := w.terrace("accounts", "--json")

	type profile struct {
		Profile   string `json:"profile"`
		SignedIn  bool   `json:"signed_in"`
		CanDelete *bool  `json:"can_delete"`
	}
	got := decode[struct {
		Accounts []struct {
			Name      string    `json:"name"`
			CanDelete *bool     `json:"can_delete"`
			Profiles  []profile `json:"profiles"`
		} `json:"accounts"`
	}](t, out)
	if code != 0 || len(got.Accounts) != 3 {
		t.Fatalf("terrace accounts --json = %d, %s; want 0 and the three accounts", code, out)
	}
	for _, a := range got.Accounts {
		names := make([]string, len(a.Profiles))
		for i, p := range a.Profiles {
			names[i] = p.Profile
			if signedOut := p.Profile == "acme-shared-apply"; p.SignedIn == signedOut || signedOut != (p.CanDelete == nil) {
				t.Errorf("%s signed in %t, can_delete %v; want signed in and checked but for acme-shared-apply", p.Profile, p.SignedIn, p.CanDelete)
			}
		}
		if !slices.Equal(names, []string{a.Name, a.Name + "-apply"}) {
			t.Errorf("%s's profiles = %v, want its plan and apply profiles", a.Name, names)
		}
		switch a.Name {
		case "acme-prod":
			if a.CanDelete == nil || !*a.CanDelete {
				t.Errorf("acme-prod can_delete %v, want true", a.CanDelete)
			}
		case "acme-shared":
			if a.CanDelete != nil {
				t.Errorf("acme-shared can_delete %v, want null: its apply profile couldn't be checked", *a.CanDelete)
			}
		}
	}
	w.golden("accounts", out)
	if _, err := os.Stat(filepath.Join(w.dir, "home", ".local", "state", "terrace", "write-access.json")); err != nil {
		t.Errorf("the write-access check's answers aren't kept in the state folder: %v", err)
	}
}

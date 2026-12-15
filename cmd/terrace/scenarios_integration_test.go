//go:build integration

package main

import (
	"bytes"
	"encoding/json/v2"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/seam"
)

const (
	legacyServer    = "acme-shared/legacy/ftp/eu-west-1/server"
	prodService     = "acme-prod/production/api/eu-west-1/service"
	stagingDatabase = "acme-staging/staging/api/eu-west-1/database"
	// stagingPassword is the master password stagingDatabase's main.tf
	// marks sensitive.
	stagingPassword = "acme-staging-db-Vq7mT2xR9kLp"
)

// toolArgs are the arguments Terragrunt ran OpenTofu's command with for the
// unit, as the run's log says of the first line of its output, nil where
// it ran none.
func (w *world) toolArgs(code seam.Code, u, command string) []string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.record(code).Dir(), "log"))
	if err != nil {
		w.t.Fatal(err)
	}
	dir := filepath.Join(w.root, filepath.FromSlash(u))
	for line := range bytes.Lines(b) {
		var said struct {
			Dir  string   `json:"working-dir"`
			Args []string `json:"tf-command-args"`
		}
		if json.Unmarshal(line, &said) == nil && said.Dir == dir && len(said.Args) > 0 && said.Args[0] == command {
			return said.Args
		}
	}
	return nil
}

// listed are the runs runs --json lists, and the document it printed.
func (w *world) listed() ([]runJSON, string) {
	w.t.Helper()
	_, out := w.terrace("runs", "--json")
	return decode[struct {
		Runs []runJSON `json:"runs"`
	}](w.t, out).Runs, out
}

// 2.S1, 2.3.6, 2.4.1, 2.4.4: a tier that never applies plans, its plan
// arguments reaching OpenTofu, and closes with its offer refused; an apply
// of the repo's root, which holds the tier's units, is refused before it
// starts, naming the tier and its units.
func TestE2EALegacyTierPlansButNeverApplies(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("plan", legacyServer)

	planned := w.wait(r.Code, 0)

	refused := decode[struct {
		OfferRefused *struct {
			Kind errkind.Kind `json:"kind"`
		} `json:"offer_refused"`
	}](t, planned.doc).OfferRefused
	if planned.State != seam.StateDone || planned.Summary == nil || planned.Summary.Totals.Add != 1 || refused == nil || refused.Kind != errkind.KindNever {
		t.Errorf("the legacy unit's plan = %s, %+v, offer refused %+v; want done, its addition planned, its offer refused never",
			planned.State, planned.Summary, refused)
	}
	w.golden("legacy-plan", planned.doc, r.Code)
	if args := w.toolArgs(r.Code, legacyServer, "plan"); !slices.Contains(args, "-lock=false") {
		t.Errorf("OpenTofu planned the legacy unit with %q, want -lock=false among them", args)
	}
	code, out := w.terrace("apply", ".", "--json")
	got := decode[refusal](t, out)
	if code != 3 || got.Error.Kind != errkind.KindNever ||
		!strings.Contains(got.Error.Message, "its tier, legacy, never allows an apply") || !strings.Contains(got.Error.Message, legacyServer) {
		t.Errorf("terrace apply . --json = %d, %+v; want 3, never, naming tier legacy and %s", code, got.Error, legacyServer)
	}
	w.golden("refusal-never-legacy", got.doc)
	if listed, out := w.listed(); len(listed) != 1 || listed[0].Code != r.Code {
		t.Errorf("terrace runs --json = %s, want the plan alone: the refused apply starts no run", out)
	}
}

// 2.S5, 2.3.19, 4.8.8, 9.2.5: a terrace.hcl terrace can't read refuses a
// start with HCL's diagnostic at its file and line, starting nothing; a run
// started before it broke can still be shown, cancelled and waited on.
func TestE2EABrokenConfigRefusesAStartButNotTheRunsUnderWay(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)
	w.edit("terrace.hcl", `apply   = "human"`, `apply   = "alow"`)

	code, out := w.terrace("plan", prodVPC, "--json")

	got := decode[refusal](t, out)
	if code != 3 || got.Error.Kind != errkind.KindConfig || !slices.Contains(got.Error.Detail, "  on terrace.hcl line 2, in default:") {
		t.Errorf("terrace plan with a broken terrace.hcl = %d, %+v; want 3, config, at terrace.hcl's line 2", code, got.Error)
	}
	w.golden("refusal-config", got.doc)
	if listed, out := w.listed(); len(listed) != 1 {
		t.Errorf("terrace runs --json = %s, want the run started before the config broke alone", out)
	}
	if code, out := w.terrace("show", string(r.Code), "--json"); code != 0 || decode[runJSON](t, out).State != seam.StateWaiting {
		t.Errorf("terrace show --json past the broken config = %d, %s; want 0, the run waiting", code, out)
	}
	if code, out := w.terrace("cancel", string(r.Code), "--json"); code != 0 || decode[runJSON](t, out).State != seam.StateCancelled {
		t.Errorf("terrace cancel --json past the broken config = %d, %s; want 0, cancelled", code, out)
	}
	if cancelled := w.wait(r.Code, 5); cancelled.State != seam.StateCancelled {
		t.Errorf("terrace wait --json past the broken config = %s, want cancelled at once", cancelled.State)
	}
}

// 2.S7, 2.3.14, 2.4.5: an apply over units whose tier names an apply
// profile for each account is refused before it starts, naming each
// account and its profile, with a command for each.
func TestE2EAnApplyAcrossAccountsIsRefused(t *testing.T) {
	w := newWorld(t, "fresh")
	// The legacy tier never applies, so its unit would refuse the root's
	// apply first (2.S1).
	if err := os.RemoveAll(filepath.Join(w.root, "acme-shared", "legacy")); err != nil {
		t.Fatal(err)
	}

	code, out := w.terrace("apply", ".", "--json")

	got := decode[refusal](t, out)
	commands := make([]string, len(got.Error.Next))
	for i, n := range got.Error.Next {
		commands[i] = n.Command
	}
	want := []string{"terrace apply acme-prod/production", "terrace apply acme-shared/shared", "terrace apply acme-staging/staging"}
	if code != 3 || got.Error.Kind != errkind.KindProfiles || !slices.Equal(commands, want) {
		t.Errorf("terrace apply . --json = %d, %+v; want 3, profiles, with %v", code, got.Error, want)
	}
	w.golden("refusal-profiles", got.doc)
	if _, listed := w.terrace("runs", "--json"); listed != "{\n  \"runs\": []\n}\n" {
		t.Errorf("a refusal left runs: %s", listed)
	}
}

// 2.S8, 2.4.2, 5.1.3: an apply that replaces a database in a tier whose
// destroy is never isn't refused: it waits for the click and the sign-in.
func TestE2EAReplacementWhereDestroyIsNeverWaitsForTheSignIn(t *testing.T) {
	w := newWorld(t, "applied")
	r := w.start("apply", prodDatabase)

	waiting := w.asked(r.Code, 1)

	if waiting.State != seam.StateWaiting || waiting.Needs != seam.NeedClickAndSignin {
		t.Errorf("the replacement = %s needing %s; want waiting for the click and the sign-in", waiting.State, waiting.Needs)
	}
	w.golden("apply-replacement", waiting.doc, r.Code)
}

// 5.1.3: in a tier a person approves that names no delete sign-in, an
// apply that deletes a resource, one that replaces one, and a destroy each
// ask for the approval alone, as any change does, and once it lands, apply.
func TestE2EADeleteWhereTheTierNamesNoSignInTakesTheApprovalAlone(t *testing.T) {
	const (
		prodALB        = "acme-prod/production/api/eu-west-1/alb"
		stagingService = "acme-staging/staging/api/eu-west-1/service"
		signIn         = "  delete_signin = \"{account}-delete\"\n}\n\ntier "
	)
	tests := []struct {
		name, verb, target, nextTier string
	}{
		{"a delete", "apply", prodALB, `"staging"`},
		{"a replace", "apply", prodDatabase, `"staging"`},
		{"a destroy", "destroy", stagingService, `"shared"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, "applied")
			w.edit("terrace.hcl", signIn+tt.nextTier, "}\n\ntier "+tt.nextTier)
			r := w.start(tt.verb, tt.target)

			waiting := w.asked(r.Code, 1)
			if waiting.State != seam.StateWaiting || waiting.Needs != seam.NeedClick || waiting.Summary == nil {
				t.Fatalf("the run = %s needing %s; want waiting for the approval alone", waiting.State, waiting.Needs)
			}
			w.approve(r.Code)
			done := w.wait(r.Code, 0)

			if done.State != seam.StateDone {
				t.Errorf("the run once approved = %s; want done, with no delete sign-in", done.State)
			}
		})
	}
}

// maskedJSON is a unit's part in a plan, as show gives it, as far as the
// sensitive value's test reads it.
type maskedJSON struct {
	Resources []maskedResource `json:"resources"`
}

// maskedResource is a resource, as show gives it, as far as the sensitive
// value's test reads it.
type maskedResource struct {
	Address    string `json:"address"`
	Attributes []struct {
		Name      string `json:"name"`
		Sensitive bool   `json:"sensitive"`
		Before    any    `json:"before"`
		After     any    `json:"after"`
	} `json:"attributes"`
}

// 3.S6, 3.4.2, 3.4.12, 7.5.1, 10.2.4: a password OpenTofu marks sensitive,
// rotated by a plan whose offer is taken, is in no field terrace prints,
// before or after, and in no file of the run's record but its log, which
// keeps OpenTofu's own text; show marks the attribute sensitive, with no
// value. An allow tier's apply plans nothing of its own, so the plan's
// offer carries the summary.
func TestE2EASensitiveValueIsMaskedEverywhere(t *testing.T) {
	w := newWorld(t, "applied")
	rotated := "acme-staging-db-Hn4wZ8cJ1sYe"
	w.edit(filepath.Join(stagingDatabase, "main.tf"), stagingPassword, rotated)
	r := w.start("plan", stagingDatabase)
	planned := w.asked(r.Code, 1)
	if planned.State != seam.StatePlanned {
		t.Fatalf("the rotation's plan = %s, want planned", planned.State)
	}
	w.passwordInNoRecordFile(r.Code, true, stagingPassword, rotated)
	w.approve(r.Code)
	done := w.wait(r.Code, 0)
	if done.State != seam.StateDone {
		t.Fatalf("the rotation = %s, want done", done.State)
	}

	unitDoc := w.shown(string(r.Code), stagingDatabase)
	resourceDoc := w.shown(string(r.Code), stagingDatabase, "terraform_data.master_password")
	runDoc := w.shown(string(r.Code))
	_, runsDoc := w.listed()

	if !sensitiveAttribute(decode[maskedJSON](t, unitDoc).Resources, "terraform_data.master_password", "triggers_replace") {
		t.Errorf("show <code> <unit> --json = %s; want master_password's triggers_replace sensitive, with no value", unitDoc)
	}
	resource := decode[struct {
		Resource maskedResource `json:"resource"`
	}](t, resourceDoc).Resource
	if !sensitiveAttribute([]maskedResource{resource}, "terraform_data.master_password", "triggers_replace") {
		t.Errorf("show <code> <unit> <address> --json = %s; want its triggers_replace sensitive, with no value", resourceDoc)
	}
	docs := map[string]string{
		"wait, planned": planned.doc, "wait, done": done.doc, "show the unit": unitDoc,
		"show the resource": resourceDoc, "show": runDoc, "runs": runsDoc,
	}
	for name, doc := range docs {
		if strings.Contains(doc, stagingPassword) || strings.Contains(doc, rotated) {
			t.Errorf("terrace %s --json holds the password:\n%s", name, doc)
		}
	}
	w.passwordInNoRecordFile(r.Code, false, stagingPassword, rotated)
	w.golden("sensitive-unit", unitDoc, r.Code)
}

// shown is what show --json prints for args, failing the test where it
// doesn't exit 0.
func (w *world) shown(args ...string) string {
	w.t.Helper()
	code, out := w.terrace(append(append([]string{"show"}, args...), "--json")...)
	if code != 0 {
		w.t.Fatalf("terrace show %q --json = %d, %s; want 0", args, code, out)
	}
	return out
}

// passwordInNoRecordFile fails the test for each file of the run's record
// but its log that holds any of passwords, and but its plan files where
// plansKept: OpenTofu's saved plans hold them in plain text, kept in the
// rounds folder while the plan's offer stands (7.5.3).
func (w *world) passwordInNoRecordFile(code seam.Code, plansKept bool, passwords ...string) {
	w.t.Helper()
	dir := w.record(code).Dir()
	for _, p := range recordFilesHolding(w.t, dir, passwords...) {
		kept := plansKept && filepath.Ext(p) == ".tfplan" && strings.HasPrefix(p, filepath.Join(dir, "rounds")+string(filepath.Separator))
		if filepath.Base(p) != "log" && !kept {
			w.t.Errorf("the run's record file %s holds the password", p)
		}
	}
}

// sensitiveAttribute reports whether the resource at address among
// resources has the attribute name, sensitive, with neither value.
func sensitiveAttribute(resources []maskedResource, address, name string) bool {
	for _, res := range resources {
		if res.Address != address {
			continue
		}
		for _, a := range res.Attributes {
			if a.Name == name {
				return a.Sensitive && a.Before == nil && a.After == nil
			}
		}
	}
	return false
}

// recordFilesHolding are the files under dir that hold any of values.
func recordFilesHolding(t *testing.T, dir string, values ...string) []string {
	t.Helper()
	var holding []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(values, func(v string) bool { return bytes.Contains(b, []byte(v)) }) {
			holding = append(holding, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return holding
}

// 4.S5, 4.2.2, 4.2.3: an apply holds its units from the moment it starts,
// so an apply of them started while it plans is refused, naming it and that
// it's planning, with watch and cancel as next steps; a plan of them
// started then runs.
func TestE2EAnApplyBesideAPlanningApplyIsRefused(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := w.hold()
	first := w.start("apply", prodVPC)
	w.holding()
	w.switches = nil

	code, out := w.terrace("apply", prodVPC, "--json")

	got := decode[refusal](t, out)
	if code != 3 || got.Error.Kind != errkind.KindOverlap || got.Error.Run == nil || got.Error.Run.Code != first.Code ||
		got.Error.Run.State != seam.StatePlanning {
		t.Errorf("the apply beside the planning apply = %d, %+v; want 3, an overlap naming %s, planning", code, got.Error, first.Code)
	}
	commands := make([]string, len(got.Error.Next))
	for i, n := range got.Error.Next {
		commands[i] = n.Command
	}
	if want := []string{"terrace watch " + string(first.Code), "terrace cancel " + string(first.Code)}; !slices.Equal(commands, want) {
		t.Errorf("the overlap's next = %q, want %q", commands, want)
	}
	w.golden("overlap-planning", got.doc, first.Code)
	plan := w.start("plan", prodVPC)
	if planned := w.asked(plan.Code, 1); planned.State != seam.StatePlanned {
		t.Errorf("the plan beside the planning apply = %s, want planned", planned.State)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
}

// 4.S7, 4.3.6, 4.3.7: where api/database's planned apply changes its
// endpoint output, api/service, which depends on it, waits for the next
// round, as its flag says.
func TestE2EAnOutputChangeHoldsItsDependentForTheNextRound(t *testing.T) {
	w := newWorld(t, "applied")
	w.switches = []string{"TERRACE_DEMO_OUTPUT_CHANGE=1"}
	r := w.start("apply", prodAPI)

	first := w.asked(r.Code, 1)

	if first.Summary == nil || !slices.Contains(first.Summary.Flags, flagJSON{Kind: seam.FlagKindNextRound, Unit: prodService}) {
		t.Errorf("round 1's summary = %+v; want api/service flagged as waiting for the next round", first.Summary)
	}
	w.golden("output-change", first.doc, r.Code)
}

// 4.S14, 4.8.2, 4.8.4, 4.8.9, 4.8.10: a cancel of an apply whose first
// round applied, and whose second round's unit is held, interrupts
// Terragrunt, waits for it, and closes cancelled: the first round's unit
// applied, the held unit cancelled, and the unit that waits on it not
// reached.
func TestE2ECancelMidApplyClosesWithWhatApplied(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := filepath.Join(w.dir, "tmp", "hold")
	w.switches = []string{"TERRACE_DEMO_HOLD=" + hold}
	r := w.start("apply", prodService, "--with-deps")
	w.asked(r.Code, 1)
	w.approve(r.Code)
	w.asked(r.Code, 2)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.approve(r.Code)
	w.holding()

	cancelling := w.background("cancel", string(r.Code), "--json")
	w.logged(r.Code, "Interrupt signal received")
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	code, out := w.ran(<-cancelling)

	cancelled := decode[runJSON](t, out)
	want := []string{prodVPC + " applied", prodDatabase + " cancelled", prodService + " not_reached"}
	if code != 0 || cancelled.State != seam.StateCancelled || !slices.Equal(cancelled.outcomes(), want) {
		t.Errorf("terrace cancel --json = %d, %s, %v; want 0, cancelled, %v", code, cancelled.State, cancelled.outcomes(), want)
	}
	w.golden("cancel-mid-apply", cancelled.doc, r.Code)
}

// 4.S18, 4.6.6, 4.8.11: a run's process killed mid-apply, as a crash or a
// reboot ends it, is closed by the record once its Terragrunt has gone:
// failed, saying it was applying, the first round's unit applied and the
// unit running then unknown, as no process was left to hear how it ended.
// runs reads it failed, and an apply of its units starts.
func TestE2EARunsProcessKilledMidApplyIsClosedWithWhatApplied(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := filepath.Join(w.dir, "tmp", "hold")
	w.switches = []string{"TERRACE_DEMO_HOLD=" + hold}
	r := w.start("apply", prodDatabase, "--with-deps")
	w.asked(r.Code, 1)
	w.approve(r.Code)
	w.asked(r.Code, 2)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.approve(r.Code)
	w.holding()
	w.gone(w.signal(r.Code, syscall.SIGKILL))
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}

	w.listedFailed(r.Code)

	closed := w.wait(r.Code, 1)
	want := []string{prodVPC + " applied", prodDatabase + " unknown"}
	if closed.State != seam.StateFailed || closed.StoppedWhile != seam.StateApplying || !slices.Equal(closed.outcomes(), want) {
		t.Errorf("the run whose process was killed = %s, stopped while %s, %v; want failed, stopped while applying, %v",
			closed.State, closed.StoppedWhile, closed.outcomes(), want)
	}
	w.golden("killed-mid-apply", closed.doc, r.Code)
	w.start("apply", prodVPC)
}

// listedFailed waits until runs --json lists the run, alone, as failed,
// for up to a minute: the run's Terragrunt applies on once its process has
// gone, and runs closes it once Terragrunt has gone too (4.6.6).
func (w *world) listedFailed(code seam.Code) {
	w.t.Helper()
	var out string
	for range 600 {
		var listed []runJSON
		if listed, out = w.listed(); len(listed) == 1 && listed[0].Code == code && listed[0].State == seam.StateFailed {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.t.Fatalf("terrace runs --json = %s, never the run failed", out)
}

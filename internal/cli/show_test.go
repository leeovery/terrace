package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// databasePlan is OpenTofu's text of api/database's plan, as the record
// keeps it: the refresh, then the actions, the Plan line and the hints.
var databasePlan = []string{
	"terraform_data.whole: Refreshing state... [id=whole]",
	"OpenTofu will perform the following actions:",
	"  # terraform_data.whole will be updated in-place",
	`  ~ resource "terraform_data" "whole" {`,
	`      ~ input = "a" -> "b"`,
	"    }",
	"  # terraform_data.part will be created",
	`  + resource "terraform_data" "part" {}`,
	"Plan: 1 to add, 1 to change, 0 to destroy.",
	strings.Repeat("─", 77),
	`    tofu apply "tfplan"`,
}

// waitingWithText is a run that waits for the click, as w.waiting has
// it, its units planned first, api/database with OpenTofu's text.
func (w *world) waitingWithText() *record.Run {
	w.t.Helper()
	run := w.start(started(config.VerbApply))
	events := []seam.Event{
		seam.UnitStarted{Unit: vpc, Phase: seam.PhasePlan, Round: 1},
		seam.UnitPlanned{Unit: vpc, Round: 1, Duration: 3 * time.Second},
		seam.UnitStarted{Unit: database, Phase: seam.PhasePlan, Round: 1},
	}
	for _, l := range databasePlan {
		events = append(events, seam.UnitOutput{Unit: database, Line: l})
	}
	events = append(events, seam.UnitPlanned{Unit: database, Round: 1, Duration: 4 * time.Second,
		Changes: []seam.Change{
			{Kind: seam.ChangeKindChange, Address: "terraform_data.whole"},
			{Kind: seam.ChangeKindAdd, Address: "terraform_data.part"},
		}})
	w.append(run, events...)
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick,
		Units: []seam.UnitChanges{{Unit: database, Changes: []seam.Change{
			{Kind: seam.ChangeKindChange, Address: "terraform_data.whole"},
			{Kind: seam.ChangeKindAdd, Address: "terraform_data.part"},
		}}},
		Unchanged: []unit.Path{vpc}, Applies: []unit.Path{database},
	}
	w.append(run, sum, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: epoch.Add(time.Hour)})
	return run
}

// Decision 72.1: show prints the run as its view settled it, as watch
// prints it with no live block, line for line, and exits 0 where watch
// exits 4 on the person it waits for.
func TestShowPrintsTheRunAsWatchSettlesIt(t *testing.T) {
	w := newWorld(t)
	w.waitingWithText()

	code, shown, stderr := w.terrace("show", "k7f2")
	watchCode, watched, _ := w.terrace("watch", "k7f2")

	if code != 0 || stderr != "" || watchCode != 4 {
		t.Errorf("terrace show = %d, %q; watch = %d; want 0 and 4", code, stderr, watchCode)
	}
	if shown != watched {
		t.Errorf("terrace show prints\n%s\nwant it as watch does\n%s", shown, watched)
	}
	for _, want := range []string{" terrace  apply acme-prod/production", "  # terraform_data.whole will be updated in-place", "     terrace watch k7f2"} {
		if !strings.Contains(shown, want) {
			t.Errorf("terrace show prints\n%s\nwant %q in it", shown, want)
		}
	}
}

// Decision 72.1: a run still going prints what has settled, then where to
// follow it, as next.
func TestShowOfARunStillGoingNamesWatchAsNext(t *testing.T) {
	w := newWorld(t)
	w.start(started(config.VerbApply), seam.UnitStarted{Unit: vpc, Phase: seam.PhasePlan, Round: 1})

	code, out, _ := w.terrace("show", "k7f2")

	want := " k7f2 is still running\n\n next\n   watch the plan\n     terrace watch k7f2\n"
	if code != 0 || !strings.HasSuffix(out, want) {
		t.Errorf("terrace show = %d,\n%s\nwant 0, ending\n%s", code, out, want)
	}
}

// Decision 72.2 and 72.3: show of a unit prints its row and OpenTofu's
// text of its plan; of an address, that resource's block alone.
func TestShowOfAUnitOrAnAddressPrintsOpenTofusText(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		want, not []string
	}{
		{"a unit", []string{"api/database"},
			[]string{"api/database  planned · 1 to add, 1 to change", "  # terraform_data.whole", "  # terraform_data.part", "Plan: 1 to add"},
			[]string{"Refreshing state", "tofu apply"}},
		{"an address in a unit", []string{"api/database", "terraform_data.whole"},
			[]string{"api/database  planned", "  # terraform_data.whole", `      ~ input = "a" -> "b"`},
			[]string{"terraform_data.part", "Plan:"}},
		{"an address alone", []string{"terraform_data.part"},
			[]string{"  # terraform_data.part will be created"},
			[]string{"terraform_data.whole"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.waitingWithText()

			code, out, stderr := w.terrace(append([]string{"show", "k7f2"}, tt.args...)...)

			if code != 0 || stderr != "" {
				t.Errorf("terrace show k7f2 %q = %d, %q; want 0", tt.args, code, stderr)
			}
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Errorf("terrace show k7f2 %q prints\n%s\nwant %q in it", tt.args, out, want)
				}
			}
			for _, not := range tt.not {
				if strings.Contains(out, not) {
					t.Errorf("terrace show k7f2 %q prints\n%s\nwant no %q in it", tt.args, out, not)
				}
			}
		})
	}
}

// Decision 72.3: show of an address prints from OpenTofu's text alone, so
// a plan JSON it can't read, which --json would need, fails nothing.
func TestShowOfAnAddressReadsNoPlanJSON(t *testing.T) {
	w := newWorld(t)
	run := w.waitingWithText()
	dir := filepath.Join(run.Dir(), "plan-json", "1", filepath.FromSlash(database.String()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tfplan.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, stderr := w.terrace("show", "k7f2", "terraform_data.whole")

	if code != 0 || stderr != "" || !strings.Contains(out, "  # terraform_data.whole will be updated in-place") {
		t.Errorf("terrace show k7f2 terraform_data.whole = %d,\n%s\nstderr %q; want 0 and its block", code, out, stderr)
	}
}
